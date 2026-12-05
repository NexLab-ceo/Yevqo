package control

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"

	"veltrix/internal/trust"
)

func TestAgentPairingInstallCommandEmbedsAuthenticatedReleaseKey(t *testing.T) {
	publicKey, _, err := trust.GenerateKeyPair()
	if err != nil { t.Fatal(err) }
	keyID, err := trust.KeyID(publicKey)
	if err != nil { t.Fatal(err) }
	code := strings.Repeat("a", 48)
	command, err := agentPairingInstallCommand(code, publicKey)
	if err != nil { t.Fatal(err) }
	if !strings.Contains(command, "YEVQO_RELEASE_KEY_ID="+keyID) { t.Fatal("pairing command does not pin the release key ID") }
	if !strings.Contains(command, "YEVQO_RELEASE_PUBLIC_KEY="+base64.StdEncoding.EncodeToString(publicKey)) { t.Fatal("pairing command does not carry the release public key") }
	if !strings.HasSuffix(command, "bash -s -- "+code) { t.Fatal("pairing command does not pass the one-time code") }
}

func TestAgentPairingInstallCommandRejectsUnsafeInput(t *testing.T) {
	publicKey, _, err := trust.GenerateKeyPair()
	if err != nil { t.Fatal(err) }
	for _, code := range []string{"", strings.Repeat("g", 48), strings.Repeat("a", 47)+";id"} {
		if _, err := agentPairingInstallCommand(code, publicKey); err == nil { t.Fatalf("unsafe pairing code accepted: %q", code) }
	}
	if _, err := agentPairingInstallCommand(strings.Repeat("a", 48), ed25519.PublicKey("short")); err == nil { t.Fatal("invalid release public key accepted") }
}
