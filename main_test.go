package main

import (
	"context"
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
