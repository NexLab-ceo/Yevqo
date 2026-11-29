package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

func controlAndroidFallbackShell() string {
	if runtime.GOOS != "android" {
		return ""
	}
	if info, err := os.Stat("/system/bin/sh"); err == nil && info.Mode().IsRegular() {
		return "/system/bin/sh"
	}
	return ""
}

func runControlCommandOutput(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	return runControlCommandWithFallback(ctx, cmd, func(candidate *exec.Cmd) ([]byte, error) {
		return candidate.Output()
	})
}

func runControlCommandCombinedOutput(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	return runControlCommandWithFallback(ctx, cmd, func(candidate *exec.Cmd) ([]byte, error) {
		return candidate.CombinedOutput()
	})
}

func runControlCommandWithFallback(ctx context.Context, cmd *exec.Cmd, run func(*exec.Cmd) ([]byte, error)) ([]byte, error) {
	return runControlCommandWithFallbackUsing(ctx, cmd, controlAndroidFallbackShell(), run)
}

func runControlCommandWithFallbackUsing(ctx context.Context, cmd *exec.Cmd, shell string, run func(*exec.Cmd) ([]byte, error)) ([]byte, error) {
	output, err := run(cmd)
	if !errors.Is(err, syscall.EACCES) || shell == "" {
		return output, err
	}
	args := []string{"-c", "exec \"$@\"", "yevqo-control", cmd.Path}
	if len(cmd.Args) > 1 {
		args = append(args, cmd.Args[1:]...)
	}
	fallback := exec.CommandContext(ctx, shell, args...)
	fallback.Dir = cmd.Dir
	fallback.Env = cmd.Env
	fallback.Stdin = cmd.Stdin
	fallback.SysProcAttr = cmd.SysProcAttr
	fallback.ExtraFiles = cmd.ExtraFiles
	fallback.WaitDelay = cmd.WaitDelay
	fallbackOutput, fallbackErr := run(fallback)
	if fallbackErr != nil {
		return fallbackOutput, fmt.Errorf("direct command execution denied: %v; Android shell fallback failed: %w", err, fallbackErr)
	}
	return fallbackOutput, nil
}
