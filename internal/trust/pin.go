package trust

import (
 "bytes"
 "crypto/ed25519"
 "encoding/base64"
 "encoding/json"
 "errors"
 "fmt"
 "os"
 "path/filepath"
)

// PinPublicKey performs trust-on-first-use pinning and rejects key changes.
func PinPublicKey(path string, presented ed25519.PublicKey) (string, error) {
 if len(presented) != ed25519.PublicKeySize { return "", errors.New("invalid presented Control Plane key") }
 keyID, err := KeyID(presented); if err != nil { return "", err }
 if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil { return "", fmt.Errorf("create trust directory: %w", err) }
 info, err := os.Lstat(path)
 if err == nil {
  if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() { return "", errors.New("pinned key must be a regular file") }
  if err := os.Chmod(path, 0o600); err != nil { return "", fmt.Errorf("secure pinned key: %w", err) }
  data, err := os.ReadFile(path); if err != nil { return "", fmt.Errorf("read pinned key: %w", err) }
  var doc struct { Version int `json:"version"`; KeyID string `json:"key_id"`; Public string `json:"public_key"` }
  if len(data) > 2048 || json.Unmarshal(data, &doc) != nil || doc.Version != 1 { return "", errors.New("invalid pinned Control Plane key") }
  pinned, err := base64.StdEncoding.DecodeString(doc.Public)
  if err != nil || len(pinned) != ed25519.PublicKeySize || doc.KeyID != keyID || !bytes.Equal(pinned, presented) { return "", errors.New("Control Plane signing key changed; refusing connection") }
  return keyID, nil
 }
 if !errors.Is(err, os.ErrNotExist) { return "", fmt.Errorf("inspect pinned key: %w", err) }
 doc := struct { Version int `json:"version"`; KeyID string `json:"key_id"`; Public string `json:"public_key"` }{1,keyID,base64.StdEncoding.EncodeToString(presented)}
 data, err := json.Marshal(doc); if err != nil { return "", err }
 tmp, err := os.CreateTemp(filepath.Dir(path), ".yevqo-pin-*"); if err != nil { return "", fmt.Errorf("create pin temporary file: %w", err) }
 tmpPath := tmp.Name(); defer os.Remove(tmpPath)
 if err := tmp.Chmod(0o600); err != nil { _ = tmp.Close(); return "", err }
 if _, err := tmp.Write(data); err != nil { _ = tmp.Close(); return "", err }
 if err := tmp.Sync(); err != nil { _ = tmp.Close(); return "", err }
 if err := tmp.Close(); err != nil { return "", err }
 if err := os.Link(tmpPath, path); err != nil {
  if errors.Is(err, os.ErrExist) { return PinPublicKey(path, presented) }
  return "", fmt.Errorf("publish pinned key: %w", err)
 }
 return keyID, nil
}
