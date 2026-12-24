package trust

import (
	
	"encoding/base64"
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLoadOrCreateKeyPairPersistsPrivateKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "keys", "command.json")
	pub1, priv1, err := LoadOrCreateKeyPair(path)
	if err != nil { t.Fatal(err) }
	pub2, priv2, err := LoadOrCreateKeyPair(path)
	if err != nil { t.Fatal(err) }
	if !bytes.Equal(pub1, pub2) || !bytes.Equal(priv1, priv2) { t.Fatal("key pair changed after reload") }
	info, err := os.Stat(path)
	if err != nil { t.Fatal(err) }
	if info.Mode().Perm() != 0o600 { t.Fatalf("key file mode = %04o, want 0600", info.Mode().Perm()) }
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil { t.Fatal(err) }
	if dir.Mode().Perm()&0o077 != 0 { t.Fatalf("key directory is not private: %04o", dir.Mode().Perm()) }
}

func TestLoadOrCreateKeyPairRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	path := filepath.Join(dir, "key.json")
	pub, priv, err := GenerateKeyPair()
	if err != nil { t.Fatal(err) }
	keyID, _ := KeyID(pub)
	data := []byte(`{"version":1,"key_id":"`+keyID+`","public_key":"`+base64.StdEncoding.EncodeToString(pub)+`","private_key":"`+base64.StdEncoding.EncodeToString(priv)+`"}`)
	if err := os.WriteFile(target, data, 0o600); err != nil { t.Fatal(err) }
	if err := os.Symlink(target, path); err != nil { t.Fatal(err) }
	if _, _, err := LoadOrCreateKeyPair(path); err == nil { t.Fatal("symlink key path accepted") }
}

func TestLoadOrCreateKeyPairConcurrentCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.json")
	const workers = 12
	publicKeys := make([][]byte, workers)
	privateKeys := make([][]byte, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			publicKeys[i], privateKeys[i], errs[i] = LoadOrCreateKeyPair(path)
		}(i)
	}
	wg.Wait()
	for i := 0; i < workers; i++ {
		if errs[i] != nil { t.Fatalf("worker %d: %v", i, errs[i]) }
		if !bytes.Equal(publicKeys[0], publicKeys[i]) || !bytes.Equal(privateKeys[0], privateKeys[i]) {
			t.Fatalf("worker %d received a different key pair", i)
		}
	}
}

func TestLoadOrCreateKeyPairRejectsCorruptPair(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.json")
	if _, _, err := LoadOrCreateKeyPair(path); err != nil { t.Fatal(err) }
	if err := os.WriteFile(path, []byte(`{"version":1,"key_id":"bad","public_key":"AA==","private_key":"AA=="}`), 0o600); err != nil { t.Fatal(err) }
	if _, _, err := LoadOrCreateKeyPair(path); err == nil { t.Fatal("corrupt key pair accepted") }
}

