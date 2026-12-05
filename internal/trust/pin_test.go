package trust

import (
 "crypto/ed25519"
 "path/filepath"
 "testing"
)

func TestPinPublicKeyPinsAndRejectsRotation(t *testing.T) {
 path := filepath.Join(t.TempDir(), "private", "control-plane.json")
 pub, _, err := GenerateKeyPair(); if err != nil { t.Fatal(err) }
 id, err := PinPublicKey(path, pub); if err != nil { t.Fatal(err) }
 again, err := PinPublicKey(path, pub); if err != nil || again != id { t.Fatalf("same key pin: id=%q err=%v", again, err) }
 other, _, err := GenerateKeyPair(); if err != nil { t.Fatal(err) }
 if _, err := PinPublicKey(path, ed25519.PublicKey(other)); err == nil { t.Fatal("key rotation was accepted without explicit approval") }
}
