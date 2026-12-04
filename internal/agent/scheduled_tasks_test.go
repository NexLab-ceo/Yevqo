package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"veltrix/internal/shared"
)

func newScheduledTaskTestHandler(t *testing.T) *CommandHandler {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sites", "demo"), 0o700); err != nil {
		t.Fatal(err)
	}
	return &CommandHandler{processes: &ProcessManager{DataRoot: root}}
}

func TestRunScheduledTaskReportsNonZeroExitAsCommandFailure(t *testing.T) {
	handler := newScheduledTaskTestHandler(t)
	payload, err := shared.Marshal(&shared.RunScheduledTask{
		SiteId: "demo", TaskID: 1, Command: "echo task-output; exit 7", TimeoutSeconds: 30,
	})
	if err != nil { t.Fatal(err) }

	result := handler.handleRunScheduledTask(&shared.Command{Id: "task-1", Payload: payload})
	if result == nil { t.Fatal("expected command result") }
	if result.Ok { t.Fatal("non-zero scheduled command exit must not be reported as success") }
	if !strings.Contains(result.Message, "status 7") {
		t.Fatalf("failure message does not contain exit status: %q", result.Message)
	}
	var output shared.ScheduledTaskResult
	if err := shared.Unmarshal(result.Payload, &output); err != nil { t.Fatal(err) }
	if output.ExitCode != 7 || !strings.Contains(output.Output, "task-output") {
		t.Fatalf("failure result did not preserve exit code and output: %#v", output)
	}
}

func TestRunScheduledTaskReportsZeroExitAsSuccess(t *testing.T) {
	handler := newScheduledTaskTestHandler(t)
	payload, err := shared.Marshal(&shared.RunScheduledTask{
		SiteId: "demo", TaskID: 2, Command: "printf task-ok", TimeoutSeconds: 30,
	})
	if err != nil { t.Fatal(err) }

	result := handler.handleRunScheduledTask(&shared.Command{Id: "task-2", Payload: payload})
	if result == nil || !result.Ok { t.Fatalf("zero-exit command should succeed: %#v", result) }
	var output shared.ScheduledTaskResult
	if err := shared.Unmarshal(result.Payload, &output); err != nil { t.Fatal(err) }
	if output.ExitCode != 0 || output.Output != "task-ok" {
		t.Fatalf("unexpected scheduled task output: %#v", output)
	}
}
