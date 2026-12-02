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

func main() {
	scenario := flag.String("scenario", "logs", "logs, panic, crash or kill (delivery belongs to monitor-remote)")
	socket := flag.String("socket", env("MONITOR_AGENT_SOCKET", "../monitor-remote/monitor-agent.sock"), "the agent API socket of monitor-remote (its AGENT_SOCKET)")
	count := flag.Int("count", 1, "copies of each log level (1-1000)")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := run(ctx, *scenario, *socket, *count); err != nil {
		slog.Error("scenario failed", "error", err)
		os.Exit(1)
	}
	slog.Info("records handed to monitor-remote, which owns delivery", "scenario", *scenario)
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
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

// die ends the process without calling the SDK. "crash": nobody recovers the
// panic, so remote reports it from the runtime's crash output. "kill": SIGKILL
// cannot be handled, so remote reports the instance as lost.
func die(scenario string) error {
	if scenario == "crash" {
		go func() { panic("intentional tester crash (not recovered)") }()
	} else if err := syscall.Kill(os.Getpid(), syscall.SIGKILL); err != nil {
		return err
	}
	select {}
}

func capturePanic(record func(message, stack string) error) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = record(fmt.Sprint(value), string(debug.Stack()))
		}
	}()
	panic("intentional tester panic (recovered and buffered)")
}
