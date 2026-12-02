package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRunRefusesAnInvalidCount(t *testing.T) {
	for _, count := range []int{0, 1001} {
		if err := run(context.Background(), "logs", "/nonexistent/agent.sock", count); err == nil {
			t.Fatalf("count %d accepted", count)
		}
	}
}

func TestRecoveredPanicRecordsDiagnostic(t *testing.T) {
	called := false
	if err := capturePanic(func(message, stack string) error {
		called = true
		if message == "" || stack == "" {
			t.Fatal("panic diagnostics missing")
		}
		return nil
	}); err != nil || !called {
		t.Fatal("panic was not recorded", err)
	}
}

func TestCLIExitCodes(t *testing.T) {
	a := startAgent(t)
	noEnv := func(string) string { return "" }
	if code := cli([]string{"-unknown"}, noEnv); code != 2 {
		t.Fatalf("invalid flag: exit %d, want 2", code)
	}
	if code := cli([]string{"-socket", a.socket, "-count", "0"}, noEnv); code != 1 {
		t.Fatalf("failed scenario: exit %d, want 1", code)
	}
	if code := cli([]string{"-socket", a.socket}, noEnv); code != 0 {
		t.Fatalf("logs scenario: exit %d, want 0", code)
	}
	// Without -socket, MONITOR_AGENT_SOCKET names the agent.
	env := func(name string) string {
		if name == "MONITOR_AGENT_SOCKET" {
			return a.socket
		}
		return ""
	}
	if code := cli([]string{"-scenario", "panic"}, env); code != 0 {
		t.Fatalf("panic scenario through the environment: exit %d, want 0", code)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.logs) != 6 {
		t.Fatalf("want 5 levels and 1 recovered panic, got %d records", len(a.logs))
	}
}

func TestFallback(t *testing.T) {
	if fallback("", "default") != "default" || fallback("set", "default") != "set" {
		t.Fatal("fallback must prefer a set value")
	}
}

// die never returns in production; with the ways to die replaced, it shows
// which one each scenario uses, and that a failed kill is reported.
func TestDieUsesTheWayOfEachScenario(t *testing.T) {
	realCrash, realKill, realHang := crash, kill, hang
	t.Cleanup(func() { crash, kill, hang = realCrash, realKill, realHang })
	var used []string
	crash = func() { used = append(used, "crash") }
	kill = func() error { used = append(used, "kill"); return nil }
	hang = func() { used = append(used, "hang") }

	for _, scenario := range []string{"crash", "kill"} {
		if err := die(scenario); err == nil {
			t.Fatalf("%s: a process that did not die must say so", scenario)
		}
	}
	if strings.Join(used, ",") != "crash,hang,kill,hang" {
		t.Fatalf("used %v", used)
	}
	kill = func() error { return errors.New("operation not permitted") }
	if err := die("kill"); err == nil || !strings.Contains(err.Error(), "not permitted") {
		t.Fatalf("a failed kill must be reported: %v", err)
	}
	// The death scenarios go to die before anything is logged.
	if err := record(context.Background(), nil, "kill", 1); err == nil || !strings.Contains(err.Error(), "not permitted") {
		t.Fatalf("the kill scenario must use die: %v", err)
	}
}
