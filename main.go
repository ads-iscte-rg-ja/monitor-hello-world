// monitor-hello-world exercises the SDK against the agent (monitor-remote) of its host.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	monitor "github.com/ads-iscte-rg-ja/monitor-go-sdk"
)

func main() { os.Exit(cli(os.Args[1:], os.Getenv)) }

const defaultSocket = "../monitor-remote/monitor-agent.sock"

// cli parses the flags, runs the scenario and returns the exit code: 0 on
// success, 1 if the scenario failed, 2 for invalid flags.
func cli(args []string, getenv func(string) string) int {
	flags := flag.NewFlagSet("monitor-hello-world", flag.ContinueOnError)
	scenario := flags.String("scenario", "logs", "logs, panic, crash or kill (delivery belongs to monitor-remote)")
	socket := flags.String("socket", fallback(getenv("MONITOR_AGENT_SOCKET"), defaultSocket), "the agent API socket of monitor-remote (its AGENT_SOCKET)")
	count := flags.Int("count", 1, "copies of each log level (1-1000)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := run(ctx, *scenario, *socket, *count); err != nil {
		slog.Error("scenario failed", "error", err)
		return 1
	}
	slog.Info("records handed to monitor-remote, which owns delivery", "scenario", *scenario)
	return 0
}

func fallback(value, otherwise string) string {
	if value != "" {
		return value
	}
	return otherwise
}

const (
	appName     = "hello-world"
	environment = "testing"
)

func run(ctx context.Context, scenario, socket string, count int) error {
	if count < 1 || count > 1000 {
		return fmt.Errorf("count must be between 1 and 1000")
	}
	// From Open to Close, remote also reports this process's death if it cannot
	// (ADR-0024).
	client, err := monitor.Open(ctx, monitor.Config{AgentSocket: socket, App: appName, Environment: environment,
		OnError: func(err error) { slog.Warn("monitor", "error", err) }})
	if err != nil {
		return err
	}
	if err := record(ctx, client, scenario, count); err != nil {
		_ = client.Close(ctx)
		return err
	}
	return client.Close(ctx)
}

func record(ctx context.Context, client *monitor.Client, scenario string, count int) error {
	switch scenario {
	case "logs":
		return recordLevels(ctx, client, count)
	case "panic":
		return capturePanic(func(message, stack string) error {
			return client.Log(ctx, monitor.LevelPanic, message, monitor.ErrorDetails{StackTrace: &stack})
		})
	case "crash", "kill":
		return die(scenario)
	default:
		return fmt.Errorf("unknown scenario %q; supported: logs, panic, crash, kill", scenario)
	}
}

func recordLevels(ctx context.Context, client *monitor.Client, count int) error {
	for i := 0; i < count; i++ {
		for _, level := range monitor.Levels {
			details := monitor.ErrorDetails{Metadata: json.RawMessage(`{"simulated":true}`)}
			if level == monitor.LevelCritical || level == monitor.LevelPanic {
				stack := string(debug.Stack())
				details.StackTrace = &stack
			}
			if err := client.Log(ctx, level, "Simulated "+strings.ToLower(level), details); err != nil {
				return err
			}
		}
	}
	return nil
}

// The ways the death scenarios end the process. Tests replace them, since the
// real ones would end the test; the subprocess tests run the real ones.
var (
	// crash panics where nobody recovers: remote reports it from the runtime's
	// crash output.
	crash = func() { go func() { panic("intentional tester crash (not recovered)") }() }
	// kill sends SIGKILL, which cannot be handled: remote reports the instance
	// as lost.
	kill = func() error { return syscall.Kill(os.Getpid(), syscall.SIGKILL) }
	// hang waits for the end of the process.
	hang = func() { select {} }
)

// die ends the process without calling the SDK, so it never reaches Close.
func die(scenario string) error {
	if scenario == "crash" {
		crash()
	} else if err := kill(); err != nil {
		return err
	}
	hang()
	return fmt.Errorf("%s: the process is still alive", scenario)
}

func capturePanic(record func(message, stack string) error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = record(fmt.Sprint(value), string(debug.Stack()))
		}
	}()
	panic("intentional tester panic (recovered and buffered)")
}
