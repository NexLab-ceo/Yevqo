package cluster

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLoadOrCreateIdentityPersistsAndSigns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "cluster", "identity.json")
	first, err := LoadOrCreateIdentity(path)
	if err != nil {
		t.Fatalf("create identity: %v", err)
	}
	second, err := LoadOrCreateIdentity(path)
	if err != nil {
		t.Fatalf("reload identity: %v", err)
	}
	if first.ID == "" || first.ID != second.ID {
		t.Fatalf("identity ID changed across reload: %q != %q", first.ID, second.ID)
	}
	if got, want := first.PublicKey(), second.PublicKey(); !equalBytes(got, want) {
		t.Fatal("public key changed across reload")
	}

	message := []byte("yevqo cluster peer handshake")
	signature, err := first.Sign(message)
	if err != nil {
		t.Fatalf("sign message: %v", err)
	}
	if !VerifySignature(second.PublicKey(), message, signature) {
		t.Fatal("signature from persisted identity did not verify")
	}
	if VerifySignature(second.PublicKey(), []byte("different message"), signature) {
		t.Fatal("signature unexpectedly verified for a different message")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat identity: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("identity permissions = %04o, want 0600", got)
	}
	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat identity directory: %v", err)
	}
	if got := dirInfo.Mode().Perm() & 0o077; got != 0 {
		t.Fatalf("identity directory is accessible to group/other: mode %04o", dirInfo.Mode().Perm())
	}
}

func TestLoadOrCreateIdentityRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	link := filepath.Join(root, "identity.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateIdentity(link); err == nil {
		t.Fatal("expected symlink identity to be rejected")
	}
}

func TestLoadOrCreateIdentityRejectsCorruptKeyPair(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	identity, err := LoadOrCreateIdentity(path)
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document identityFile
	if err := json.Unmarshal(contents, &document); err != nil {
		t.Fatal(err)
	}
	publicKey, err := base64.StdEncoding.DecodeString(document.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	publicKey[0] ^= 1
	document.PublicKey = base64.StdEncoding.EncodeToString(ed25519.PublicKey(publicKey))
	contents, err = json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateIdentity(path); err == nil {
		t.Fatal("expected corrupted identity to be rejected")
	}
	if identity.ID == "" {
		t.Fatal("created identity has an empty ID")
	}
}

func TestLoadOrCreateIdentityConcurrentCreationKeepsOneIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	const workers = 8
	ids := make(chan string, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			identity, err := LoadOrCreateIdentity(path)
			if err != nil {
				errs <- err
				return
			}
			ids <- identity.ID
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Errorf("concurrent identity creation: %v", err)
	}
	var expected string
	for id := range ids {
		if expected == "" {
			expected = id
		} else if id != expected {
			t.Fatalf("concurrent starts produced different node IDs: %q and %q", expected, id)
		}
	}
}
