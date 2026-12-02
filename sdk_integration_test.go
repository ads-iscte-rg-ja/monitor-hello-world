package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	monitorsdk "github.com/ads-iscte-rg-ja/monitor-go-sdk"
)

// Test fixtures only: emulate the database remote prepares using its actual
// local SQL file. Application production code never executes this schema.
func preparedTestBuffer(t *testing.T) (*sql.DB, string) {
	t.Helper()
	schema, err := os.ReadFile(filepath.Join("..", "monitor-remote", "database", "schema.sql"))
	if err != nil {
		t.Fatal("this integration test requires the workspace's local remote schema", err)
	}
	path := filepath.Join(t.TempDir(), "prepared.db")
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("_journal_mode", "WAL")
	q.Set("_synchronous", "FULL")
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatal(err)
	}
	return db, path
}

func TestSDKWritesPreparedBufferAtomically(t *testing.T) {
	fixture, path := preparedTestBuffer(t)
	client, err := monitorsdk.Open(context.Background(), monitorsdk.Config{BufferPath: path, App: "app", Environment: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(context.Background())
	stack := "diagnostic stack"
	if err := client.Log(context.Background(), "ERROR", "failure", monitorsdk.ErrorDetails{StackTrace: &stack, Metadata: json.RawMessage(`{"route":"/orders"}`)}); err != nil {
		t.Fatal(err)
	}
	var storedStack string
	if err := fixture.QueryRow(`SELECT e.stack_trace FROM error_logs e JOIN delivery_status d ON d.record_type='error_log' AND d.record_id=e.id WHERE d.sent_at IS NULL`).Scan(&storedStack); err != nil || storedStack != stack {
		t.Fatal("shared SQLite contract mismatch", err)
	}
	if _, err := fixture.Exec(`CREATE TRIGGER fail_queue BEFORE INSERT ON delivery_status BEGIN SELECT RAISE(ABORT,'injected queue failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := client.Log(context.Background(), "ERROR", "must roll back"); err == nil {
		t.Fatal("queue failure was ignored")
	}
	var count int
	if err := fixture.QueryRow("SELECT COUNT(*) FROM error_logs").Scan(&count); err != nil || count != 1 {
		t.Fatal("error escaped queue transaction", err)
	}
}

func TestApplicationUsesSDKWithoutInitializingTables(t *testing.T) {
	fixture, path := preparedTestBuffer(t)
	if err := run(context.Background(), "logs", path, 1); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), "panic", path, 1); err != nil {
		t.Fatal(err)
	}
	var logs, pending int
	if err := fixture.QueryRow("SELECT COUNT(*) FROM error_logs").Scan(&logs); err != nil {
		t.Fatal(err)
	}
	if err := fixture.QueryRow("SELECT COUNT(*) FROM delivery_status WHERE sent_at IS NULL").Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if logs != 6 || pending != 6 {
		t.Fatalf("logs=%d pending=%d, want 6 each", logs, pending)
	}
	if err := run(context.Background(), "unknown", path, 1); err == nil {
		t.Fatal("unknown scenario accepted")
	}
	// Every run ended with Close, so remote has no death to report (ADR-0024).
	var stopped, instances int
	if err := fixture.QueryRow("SELECT COUNT(*), COALESCE(SUM(state='stopped'),0) FROM app_instances WHERE app_name='hello-world'").Scan(&instances, &stopped); err != nil {
		t.Fatal(err)
	}
	if instances != 3 || stopped != 3 {
		t.Fatalf("instances=%d stopped=%d, want 3 each", instances, stopped)
	}
}

// deathHelperEnv makes the test binary run a scenario that kills the process.
const deathHelperEnv = "HELLO_WORLD_DEATH_HELPER"

func TestDeathHelperProcess(t *testing.T) {
	scenario, path, ok := strings.Cut(os.Getenv(deathHelperEnv), ":")
	if !ok {
		t.Skip("helper process for TestDeathScenariosLeaveARunningInstance")
	}
	t.Fatal(run(context.Background(), scenario, path, 1))
}

// The crash and kill scenarios die without Close: the instance stays running
// for remote to find, and only the crash leaves the runtime's crash output.
func TestDeathScenariosLeaveARunningInstance(t *testing.T) {
	for _, test := range []struct {
		scenario  string
		wantCrash bool
	}{{"crash", true}, {"kill", false}} {
		t.Run(test.scenario, func(t *testing.T) {
			fixture, path := preparedTestBuffer(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestDeathHelperProcess$")
			cmd.Env = append(os.Environ(), deathHelperEnv+"="+test.scenario+":"+path)
			if err := cmd.Run(); err == nil {
				t.Fatal("the scenario was expected to kill the process")
			}
			var state string
			if err := fixture.QueryRow("SELECT state FROM app_instances WHERE id=1").Scan(&state); err != nil || state != "running" {
				t.Fatalf("state=%q err=%v, want running", state, err)
			}
			output, err := os.ReadFile(path + ".crash/1.log") // the crash output convention (ADR-0024)
			if err != nil {
				t.Fatal(err)
			}
			if crashed := strings.Contains(string(output), "panic: intentional tester crash"); crashed != test.wantCrash {
				t.Fatalf("crash output %q, want crash=%v", output, test.wantCrash)
			}
		})
	}
}
