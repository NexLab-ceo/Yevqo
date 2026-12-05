package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const replayHistoryLimit = 256

type replayState struct {
	LastSequence uint64   `json:"last_sequence"`
	CommandIDs   []string `json:"command_ids"`
}

type replayDocument struct {
	Version int                    `json:"version"`
	Keys    map[string]replayState `json:"keys"`
}

// ReplayGuard persists accepted command IDs and sequence watermarks.
// Accept must complete successfully before the caller acknowledges or executes a command.
type ReplayGuard struct {
	mu   sync.Mutex
	path string
	doc  replayDocument
}

func OpenReplayGuard(path string) (*ReplayGuard, error) {
	if strings.TrimSpace(path) == "" { return nil, errors.New("replay state path is required") }
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { return nil, fmt.Errorf("create replay state directory: %w", err) }
	guard := &ReplayGuard{path:path, doc:replayDocument{Version:1, Keys:map[string]replayState{}}}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) { return guard, nil }
	if err != nil { return nil, fmt.Errorf("inspect replay state: %w", err) }
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() { return nil, errors.New("replay state must be a regular file") }
	if err := os.Chmod(path, 0o600); err != nil { return nil, fmt.Errorf("secure replay state: %w", err) }
	data, err := os.ReadFile(path)
	if err != nil { return nil, fmt.Errorf("read replay state: %w", err) }
	if len(data) > 1<<20 { return nil, errors.New("replay state exceeds 1 MiB") }
	if err := json.Unmarshal(data, &guard.doc); err != nil { return nil, fmt.Errorf("parse replay state: %w", err) }
	if guard.doc.Version != 1 || guard.doc.Keys == nil { return nil, errors.New("unsupported or invalid replay state") }
	for key, state := range guard.doc.Keys {
		if key == "" || len(state.CommandIDs) > replayHistoryLimit { return nil, errors.New("invalid replay state entry") }
	}
	return guard, nil
}

// Accept rejects duplicate IDs and non-increasing sequence numbers. The update
// is durably written before success is returned, so callers can fail closed.
func (g *ReplayGuard) Accept(command SignedCommand) error {
	if g == nil { return errors.New("replay guard is not initialized") }
	if command.KeyID == "" || command.TargetID == "" || command.CommandID == "" || command.Sequence == 0 {
		return errors.New("signed command replay identity is incomplete")
	}
	key := command.KeyID + ":" + command.TargetID
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.doc.Keys[key]
	if command.Sequence == state.LastSequence && len(state.CommandIDs) > 0 && state.CommandIDs[len(state.CommandIDs)-1] == command.CommandID {
		// An exact signed retransmission is safe: the Agent's in-memory command
		// deduplicator will ACK it without executing it a second time.
		return nil
	}
	if command.Sequence <= state.LastSequence { return errors.New("signed command sequence has already been accepted") }
	for _, id := range state.CommandIDs {
		if id == command.CommandID { return errors.New("signed command ID has already been accepted") }
	}
	next := replayState{LastSequence:command.Sequence, CommandIDs:append(append([]string(nil), state.CommandIDs...), command.CommandID)}
	if len(next.CommandIDs) > replayHistoryLimit { next.CommandIDs = append([]string(nil), next.CommandIDs[len(next.CommandIDs)-replayHistoryLimit:]...) }
	g.doc.Keys[key] = next
	if err := g.persistLocked(); err != nil {
		if state.LastSequence == 0 && len(state.CommandIDs) == 0 { delete(g.doc.Keys, key) } else { g.doc.Keys[key] = state }
		return err
	}
	return nil
}

func (g *ReplayGuard) persistLocked() error {
	data, err := json.Marshal(g.doc)
	if err != nil { return fmt.Errorf("encode replay state: %w", err) }
	dir := filepath.Dir(g.path)
	tmp, err := os.CreateTemp(dir, ".yevqo-replay-*")
	if err != nil { return fmt.Errorf("create replay state temporary file: %w", err) }
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil { _ = tmp.Close(); return fmt.Errorf("secure replay state temporary file: %w", err) }
	if _, err := tmp.Write(data); err != nil { _ = tmp.Close(); return fmt.Errorf("write replay state: %w", err) }
	if err := tmp.Sync(); err != nil { _ = tmp.Close(); return fmt.Errorf("sync replay state: %w", err) }
	if err := tmp.Close(); err != nil { return fmt.Errorf("close replay state: %w", err) }
	if err := os.Rename(tmpPath, g.path); err != nil { return fmt.Errorf("publish replay state: %w", err) }
	if handle, err := os.Open(dir); err == nil { _ = handle.Sync(); _ = handle.Close() }
	return nil
}
