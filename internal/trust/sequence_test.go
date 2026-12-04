package trust

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSequenceCounterPersistsAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "sequence.json")
	counter, err := OpenSequenceCounter(path)
	if err != nil { t.Fatal(err) }
	first, err := counter.Next()
	if err != nil || first != 1 { t.Fatalf("first sequence = %d, err=%v", first, err) }
	second, err := counter.Next()
	if err != nil || second != 2 { t.Fatalf("second sequence = %d, err=%v", second, err) }
	reloaded, err := OpenSequenceCounter(path)
	if err != nil { t.Fatal(err) }
	third, err := reloaded.Next()
	if err != nil || third != 3 { t.Fatalf("reloaded sequence = %d, err=%v", third, err) }
}

func TestSequenceCounterRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target, path := filepath.Join(dir, "target"), filepath.Join(dir, "sequence.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"last":5}`), 0o600); err != nil { t.Fatal(err) }
	if err := os.Symlink(target, path); err != nil { t.Fatal(err) }
	if _, err := OpenSequenceCounter(path); err == nil { t.Fatal("symlink sequence state accepted") }
}
