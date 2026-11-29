package control

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestControlCommandFallbackPreservesArguments(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "termux-tool")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '<%s>\\n' \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	shell, err := exec.LookPath("sh")
	if err != nil { t.Fatal(err) }
	ctx := context.Background()
	cmd := exec.CommandContext(ctx, binary, "--version", "argument")
	attempts := 0
	output, err := runControlCommandWithFallbackUsing(ctx, cmd, shell, func(candidate *exec.Cmd) ([]byte, error) {
		attempts++
		if attempts == 1 { return nil, syscall.EACCES }
		return candidate.CombinedOutput()
	})
	if err != nil { t.Fatalf("expected fallback to succeed: %v", err) }
	if attempts != 2 || !strings.Contains(string(output), "<--version>") || !strings.Contains(string(output), "<argument>") {
		t.Fatalf("fallback did not preserve argv: attempts=%d output=%q", attempts, output)
	}
}
