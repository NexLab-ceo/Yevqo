package trust

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplayGuardPersistsSequenceAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "replay.json")
	guard, err := OpenReplayGuard(path)
	if err != nil { t.Fatal(err) }
	command := SignedCommand{KeyID:"key-a", TargetID:"agent-1", CommandID:"cmd-1", Sequence:1}
	if err := guard.Accept(command); err != nil { t.Fatalf("accept first command: %v", err) }
	reloaded, err := OpenReplayGuard(path)
	if err != nil { t.Fatal(err) }
	if err := reloaded.Accept(command); err != nil { t.Fatalf("exact retransmission rejected after restart: %v", err) }
	command.CommandID = "cmd-2"
	command.Sequence = 2
	if err := reloaded.Accept(command); err != nil { t.Fatalf("accept next command: %v", err) }
	command.Sequence = 1
	command.CommandID = "cmd-3"
	if err := reloaded.Accept(command); err == nil { t.Fatal("stale sequence accepted") }
}

func TestReplayGuardRejectsDuplicateIDWithHigherSequence(t *testing.T) {
	guard, err := OpenReplayGuard(filepath.Join(t.TempDir(), "replay.json"))
	if err != nil { t.Fatal(err) }
	first := SignedCommand{KeyID:"key-a", TargetID:"agent-1", CommandID:"same", Sequence:1}
	if err := guard.Accept(first); err != nil { t.Fatal(err) }
	first.Sequence = 2
	if err := guard.Accept(first); err == nil { t.Fatal("duplicate command ID accepted with a new sequence") }
}

func TestReplayGuardScopesSequencesByTarget(t *testing.T) {
	guard, err := OpenReplayGuard(filepath.Join(t.TempDir(), "replay.json"))
	if err != nil { t.Fatal(err) }
	first := SignedCommand{KeyID:"key-a", TargetID:"agent-1", CommandID:"cmd-1", Sequence:1}
	if err := guard.Accept(first); err != nil { t.Fatal(err) }
	first.TargetID = "agent-2"
	if err := guard.Accept(first); err != nil { t.Fatalf("independent target sequence rejected: %v", err) }
}

func TestReplayGuardRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	path := filepath.Join(dir, "replay.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"keys":{}}`), 0o600); err != nil { t.Fatal(err) }
	if err := os.Symlink(target, path); err != nil { t.Fatal(err) }
	if _, err := OpenReplayGuard(path); err == nil { t.Fatal("symlink replay state accepted") }
}

func TestReplayGuardAllowsOnlyExactLatestRetransmission(t *testing.T) {
 path := filepath.Join(t.TempDir(), "private", "replay.json")
 guard, err := OpenReplayGuard(path); if err != nil { t.Fatal(err) }
 first := SignedCommand{KeyID:"key-a", TargetID:"device-a", CommandID:"command-a", Sequence:1}
 if err := guard.Accept(first); err != nil { t.Fatal(err) }
 if err := guard.Accept(first); err != nil { t.Fatalf("exact retransmission rejected: %v", err) }
 changed := first; changed.CommandID = "command-b"
 if err := guard.Accept(changed); err == nil { t.Fatal("same sequence with another command ID accepted") }
 older := first; older.Sequence = 1; older.CommandID = "command-old"
 if err := guard.Accept(older); err == nil { t.Fatal("stale command accepted") }
}
