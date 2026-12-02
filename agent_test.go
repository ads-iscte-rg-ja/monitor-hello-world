package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/ads-iscte-rg-ja/monitor-api/gen/go/monitor/agent/v1"
	"google.golang.org/grpc"
)

// agent stands in for monitor-remote's agent API: it records what the
// application sends through the SDK.
type agent struct {
	agentv1.UnimplementedAgentServiceServer
	socket, crashDir string

	mu      sync.Mutex
	apps    []string
	logs    []*agentv1.LogRequest
	closed  int
	started int
}

func startAgent(t *testing.T) *agent {
	t.Helper()
	dir := t.TempDir()
	a := &agent{socket: filepath.Join(dir, "agent.sock"), crashDir: dir}
	listener, err := net.Listen("unix", a.socket)
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	agentv1.RegisterAgentServiceServer(server, a)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	return a
}

func (a *agent) Register(_ context.Context, req *agentv1.RegisterRequest) (*agentv1.RegisterResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.started++
	a.apps = append(a.apps, req.GetAppName()+"/"+req.GetEnvironment())
	id := int64(a.started)
	return &agentv1.RegisterResponse{InstanceId: id, CrashOutputPath: filepath.Join(a.crashDir, strconv.FormatInt(id, 10)+".log")}, nil
}

func (a *agent) Log(_ context.Context, req *agentv1.LogRequest) (*agentv1.LogResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logs = append(a.logs, req)
	return &agentv1.LogResponse{}, nil
}

func (a *agent) Renew(context.Context, *agentv1.RenewRequest) (*agentv1.RenewResponse, error) {
	return &agentv1.RenewResponse{}, nil
}

func (a *agent) Close(context.Context, *agentv1.CloseRequest) (*agentv1.CloseResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed++
	return &agentv1.CloseResponse{}, nil
}

func TestScenariosLogThroughTheAgentAndCloseCleanly(t *testing.T) {
	a := startAgent(t)
	for _, scenario := range []string{"logs", "panic"} {
		if err := run(context.Background(), scenario, a.socket, 1); err != nil {
			t.Fatalf("%s: %v", scenario, err)
		}
	}
	if err := run(context.Background(), "unknown", a.socket, 1); err == nil {
		t.Fatal("unknown scenario accepted")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.logs) != 6 {
		t.Fatalf("want 5 levels and 1 recovered panic, got %d records", len(a.logs))
	}
	if last := a.logs[5]; last.GetLevel() != agentv1.Level_LEVEL_PANIC || last.GetStackTrace() == "" {
		t.Fatalf("the recovered panic must carry its stack trace: %+v", last)
	}
	// Every run, even the failed one, ends with Close: no death to report.
	if a.started != 3 || a.closed != 3 || a.apps[0] != "hello-world/testing" {
		t.Fatalf("registered=%d closed=%d apps=%v", a.started, a.closed, a.apps)
	}
}

func TestRunWithTheAgentDownReportsUndeliveredRecords(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := run(ctx, "logs", filepath.Join(t.TempDir(), "absent.sock"), 1)
	if err == nil || !strings.Contains(err.Error(), "not delivered") {
		t.Fatalf("records that never reached the agent must be reported: %v", err)
	}
}

// deathHelperEnv makes the test binary run a scenario that kills the process.
const deathHelperEnv = "HELLO_WORLD_DEATH_HELPER"

func TestDeathHelperProcess(t *testing.T) {
	scenario, socket, ok := strings.Cut(os.Getenv(deathHelperEnv), ":")
	if !ok {
		t.Skip("helper process for TestDeathScenariosNeverClose")
	}
	t.Fatal(run(context.Background(), scenario, socket, 1))
}

// The crash and kill scenarios die without Close, so the agent reports them;
// only the crash leaves the runtime's crash output.
func TestDeathScenariosNeverClose(t *testing.T) {
	for _, test := range []struct {
		scenario  string
		wantCrash bool
	}{{"crash", true}, {"kill", false}} {
		t.Run(test.scenario, func(t *testing.T) {
			a := startAgent(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestDeathHelperProcess$")
			cmd.Env = append(os.Environ(), deathHelperEnv+"="+test.scenario+":"+a.socket)
			if err := cmd.Run(); err == nil {
				t.Fatal("the scenario was expected to kill the process")
			}
			a.mu.Lock()
			closed := a.closed
			a.mu.Unlock()
			if closed != 0 {
				t.Fatal("a dead process never closes its instance")
			}
			output, err := os.ReadFile(filepath.Join(a.crashDir, "1.log"))
			if err != nil {
				t.Fatal(err)
			}
			if crashed := strings.Contains(string(output), "panic: intentional tester crash"); crashed != test.wantCrash {
				t.Fatalf("crash output %q, want crash=%v", output, test.wantCrash)
			}
		})
	}
}
