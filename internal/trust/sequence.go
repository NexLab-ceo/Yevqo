package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type sequenceDocument struct {
	Version int    `json:"version"`
	Last    uint64 `json:"last"`
}

// SequenceCounter allocates strictly increasing command sequence numbers and
// persists each allocation before returning it to the caller.
type SequenceCounter struct {
	mu sync.Mutex
	path string
	last uint64
}

func OpenSequenceCounter(path string) (*SequenceCounter, error) {
	if path == "" { return nil, errors.New("command sequence path is required") }
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { return nil, fmt.Errorf("create sequence directory: %w", err) }
	counter := &SequenceCounter{path:path}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) { return counter, nil }
	if err != nil { return nil, fmt.Errorf("inspect command sequence: %w", err) }
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() { return nil, errors.New("command sequence must be a regular file") }
	if err := os.Chmod(path, 0o600); err != nil { return nil, fmt.Errorf("secure command sequence: %w", err) }
	data, err := os.ReadFile(path)
	if err != nil { return nil, fmt.Errorf("read command sequence: %w", err) }
	if len(data) > 1024 { return nil, errors.New("command sequence file is too large") }
	var doc sequenceDocument
	if err := json.Unmarshal(data, &doc); err != nil { return nil, fmt.Errorf("parse command sequence: %w", err) }
	if doc.Version != 1 { return nil, errors.New("unsupported command sequence format") }
	counter.last = doc.Last
	return counter, nil
}

func (c *SequenceCounter) Next() (uint64, error) {
	if c == nil { return 0, errors.New("command sequence counter is not initialized") }
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last == ^uint64(0) { return 0, errors.New("command sequence exhausted") }
	next := c.last + 1
	data, err := json.Marshal(sequenceDocument{Version:1, Last:next})
	if err != nil { return 0, fmt.Errorf("encode command sequence: %w", err) }
	dir := filepath.Dir(c.path)
	tmp, err := os.CreateTemp(dir, ".yevqo-sequence-*")
	if err != nil { return 0, fmt.Errorf("create sequence temporary file: %w", err) }
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil { _ = tmp.Close(); return 0, fmt.Errorf("secure sequence temporary file: %w", err) }
	if _, err := tmp.Write(data); err != nil { _ = tmp.Close(); return 0, fmt.Errorf("write command sequence: %w", err) }
	if err := tmp.Sync(); err != nil { _ = tmp.Close(); return 0, fmt.Errorf("sync command sequence: %w", err) }
	if err := tmp.Close(); err != nil { return 0, fmt.Errorf("close command sequence: %w", err) }
	if err := os.Rename(tmpPath, c.path); err != nil { return 0, fmt.Errorf("publish command sequence: %w", err) }
	if handle, err := os.Open(dir); err == nil { _ = handle.Sync(); _ = handle.Close() }
	c.last = next
	return next, nil
}
