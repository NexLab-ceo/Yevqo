package trust

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type keyFile struct {
	Version int    `json:"version"`
	KeyID   string `json:"key_id"`
	Public  string `json:"public_key"`
	Private string `json:"private_key"`
}

// LoadOrCreateKeyPair loads or atomically creates a signing key at path.
// Callers must place path in private application storage, never shared /sdcard.
func LoadOrCreateKeyPair(path string) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	if path == "" { return nil, nil, errors.New("Yevqo signing key path is required") }
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil { return nil, nil, fmt.Errorf("create signing key directory: %w", err) }
	if pub, priv, err := readKeyPair(path); err == nil { return pub, priv, nil } else if !errors.Is(err, os.ErrNotExist) { return nil, nil, err }
	pub, priv, err := GenerateKeyPair()
	if err != nil { return nil, nil, err }
	keyID, _ := KeyID(pub)
	document := keyFile{Version:1, KeyID:keyID, Public:base64.StdEncoding.EncodeToString(pub), Private:base64.StdEncoding.EncodeToString(priv)}
	data, err := json.MarshalIndent(document, "", "  ")
	if err != nil { return nil, nil, fmt.Errorf("encode signing key: %w", err) }
	tmp, err := os.CreateTemp(dir, ".yevqo-signing-key-*")
	if err != nil { return nil, nil, fmt.Errorf("create signing key temporary file: %w", err) }
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil { _ = tmp.Close(); return nil, nil, fmt.Errorf("secure signing key: %w", err) }
	if _, err := tmp.Write(data); err != nil { _ = tmp.Close(); return nil, nil, fmt.Errorf("write signing key: %w", err) }
	if err := tmp.Sync(); err != nil { _ = tmp.Close(); return nil, nil, fmt.Errorf("sync signing key: %w", err) }
	if err := tmp.Close(); err != nil { return nil, nil, fmt.Errorf("close signing key: %w", err) }
	if err := os.Link(tmpPath, path); err != nil {
		if errors.Is(err, os.ErrExist) { return readKeyPair(path) }
		return nil, nil, fmt.Errorf("publish signing key without replacement: %w", err)
	}
	if handle, err := os.Open(dir); err == nil { _ = handle.Sync(); _ = handle.Close() }
	return pub, priv, nil
}

func readKeyPair(path string) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	info, err := os.Lstat(path)
	if err != nil { return nil, nil, fmt.Errorf("inspect Yevqo signing key: %w", err) }
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() { return nil, nil, errors.New("Yevqo signing key must be a regular file") }
	if err := os.Chmod(path, 0o600); err != nil { return nil, nil, fmt.Errorf("secure Yevqo signing key permissions: %w", err) }
	data, err := os.ReadFile(path)
	if err != nil { return nil, nil, fmt.Errorf("read Yevqo signing key: %w", err) }
	if len(data) > 4096 { return nil, nil, errors.New("Yevqo signing key file is too large") }
	var document keyFile
	if err := json.Unmarshal(data, &document); err != nil { return nil, nil, fmt.Errorf("parse Yevqo signing key: %w", err) }
	if document.Version != 1 { return nil, nil, errors.New("unsupported Yevqo signing key format") }
	pub, err := base64.StdEncoding.DecodeString(document.Public)
	if err != nil || len(pub) != ed25519.PublicKeySize { return nil, nil, errors.New("invalid Yevqo signing public key") }
	priv, err := base64.StdEncoding.DecodeString(document.Private)
	if err != nil || len(priv) != ed25519.PrivateKeySize { return nil, nil, errors.New("invalid Yevqo signing private key") }
	derived := ed25519.PrivateKey(priv).Public().(ed25519.PublicKey)
	if !ed25519.PublicKey(pub).Equal(derived) { return nil, nil, errors.New("Yevqo signing key pair does not match") }
	keyID, _ := KeyID(ed25519.PublicKey(pub))
	if document.KeyID != keyID { return nil, nil, errors.New("Yevqo signing key ID does not match public key") }
	return ed25519.PublicKey(append([]byte(nil), pub...)), ed25519.PrivateKey(append([]byte(nil), priv...)), nil
}
