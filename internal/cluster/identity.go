package cluster

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const identityFormatVersion = 1

// Identity is the durable cryptographic identity of one Control Plane node.
// The private key is never exposed by the public API.
type Identity struct {
	ID         string
	publicKey  ed25519.PublicKey
	privateKey ed25519.PrivateKey
}

type identityFile struct {
	Version    int    `json:"version"`
	ID         string `json:"id"`
	PublicKey  string `json:"public_key"`
	PrivateKey string `json:"private_key"`
}

// LoadOrCreateIdentity loads a node identity or creates one atomically.
// The identity file contains a signing key and must remain in private app storage.
func LoadOrCreateIdentity(path string) (*Identity, error) {
	if path == "" {
		return nil, errors.New("cluster identity path is required")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create cluster identity directory: %w", err)
	}

	if identity, err := readIdentity(path); err == nil {
		return identity, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate cluster identity key: %w", err)
	}
	identity := &Identity{
		ID:         nodeID(publicKey),
		publicKey:  publicKey,
		privateKey: privateKey,
	}
	document := identityFile{
		Version:    identityFormatVersion,
		ID:         identity.ID,
		PublicKey:  base64.StdEncoding.EncodeToString(publicKey),
		PrivateKey: base64.StdEncoding.EncodeToString(privateKey),
	}
	contents, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode cluster identity: %w", err)
	}

	// Write a complete private temporary file, then hard-link it into place.
	// Unlike rename, Link fails if another process has already created the path,
	// so concurrent Control Plane starts cannot silently replace node identity.
	tmp, err := os.CreateTemp(dir, ".cluster-identity-*")
	if err != nil {
		return nil, fmt.Errorf("create temporary cluster identity: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("secure temporary cluster identity: %w", err)
	}
	if _, err := tmp.Write(contents); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("write cluster identity: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("sync cluster identity: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close cluster identity: %w", err)
	}

	if err := os.Link(tmpPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return readIdentity(path)
		}
		return nil, fmt.Errorf("publish cluster identity without replacement: %w", err)
	}
	if dirHandle, err := os.Open(dir); err == nil {
		_ = dirHandle.Sync()
		_ = dirHandle.Close()
	}
	return identity, nil
}

func readIdentity(path string) (*Identity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("inspect cluster identity: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("cluster identity must be a regular file, not a symlink or special file")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("secure cluster identity permissions: %w", err)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read cluster identity: %w", err)
	}
	var document identityFile
	if err := json.Unmarshal(contents, &document); err != nil {
		return nil, fmt.Errorf("parse cluster identity: %w", err)
	}
	if document.Version != identityFormatVersion {
		return nil, fmt.Errorf("unsupported cluster identity format version %d", document.Version)
	}
	publicKey, err := base64.StdEncoding.DecodeString(document.PublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return nil, errors.New("cluster identity contains an invalid public key")
	}
	privateKey, err := base64.StdEncoding.DecodeString(document.PrivateKey)
	if err != nil || len(privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("cluster identity contains an invalid private key")
	}
	derivedPublicKey := ed25519.PrivateKey(privateKey).Public().(ed25519.PublicKey)
	if !equalBytes(publicKey, derivedPublicKey) {
		return nil, errors.New("cluster identity public/private key mismatch")
	}
	expectedID := nodeID(publicKey)
	if document.ID != expectedID {
		return nil, errors.New("cluster identity ID does not match its public key")
	}
	return &Identity{
		ID:         expectedID,
		publicKey:  ed25519.PublicKey(append([]byte(nil), publicKey...)),
		privateKey: ed25519.PrivateKey(append([]byte(nil), privateKey...)),
	}, nil
}

// PublicKey returns a copy of the node's Ed25519 public key.
func (i *Identity) PublicKey() ed25519.PublicKey {
	if i == nil {
		return nil
	}
	return append(ed25519.PublicKey(nil), i.publicKey...)
}

// Sign signs a peer-protocol message with this node's private key.
func (i *Identity) Sign(message []byte) ([]byte, error) {
	if i == nil || len(i.privateKey) != ed25519.PrivateKeySize {
		return nil, errors.New("cluster identity is not initialized")
	}
	return ed25519.Sign(i.privateKey, message), nil
}

// VerifySignature verifies a message against an explicitly trusted node key.
func VerifySignature(publicKey ed25519.PublicKey, message, signature []byte) bool {
	return len(publicKey) == ed25519.PublicKeySize && ed25519.Verify(publicKey, message, signature)
}

func nodeID(publicKey ed25519.PublicKey) string {
	sum := sha256.Sum256(publicKey)
	return "node-" + hex.EncodeToString(sum[:16])
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
