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

func startControlCommandWithFallback(ctx context.Context, cmd *exec.Cmd) (*exec.Cmd, error) {
	if err := cmd.Start(); err == nil {
		return cmd, nil
	} else if !errors.Is(err, syscall.EACCES) {
		return nil, err
	}
	shell := controlAndroidFallbackShell()
	if shell == "" {
		return nil, err
	}
	args := []string{"-c", "exec \"$@\"", "yevqo-control", cmd.Path}
	if len(cmd.Args) > 1 {
		args = append(args, cmd.Args[1:]...)
	}
	fallback := exec.CommandContext(ctx, shell, args...)
	fallback.Dir = cmd.Dir
	fallback.Env = cmd.Env
	fallback.Stdin = cmd.Stdin
	fallback.Stdout = cmd.Stdout
	fallback.Stderr = cmd.Stderr
	fallback.SysProcAttr = cmd.SysProcAttr
	fallback.ExtraFiles = cmd.ExtraFiles
	fallback.WaitDelay = cmd.WaitDelay
	if cmd.Cancel != nil {
		fallback.Cancel = func() error {
			if fallback.Process == nil {
				return os.ErrProcessDone
			}
			if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
				return syscall.Kill(-fallback.Process.Pid, syscall.SIGKILL)
			}
			return fallback.Process.Kill()
		}
	}
	if fallbackErr := fallback.Start(); fallbackErr != nil {
		return nil, fmt.Errorf("direct command execution denied: %v; Android shell fallback failed: %w", err, fallbackErr)
	}
	return fallback, nil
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
