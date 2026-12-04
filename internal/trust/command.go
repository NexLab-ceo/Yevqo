package trust

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

const (
	commandDomain = "yevqo:agent-command:v1"
	maxCommandTTL = 10 * time.Minute
	maxClockSkew  = 30 * time.Second
)

// SignedCommand authenticates the exact command bytes and their destination.
// Signature is Ed25519 over a domain-separated, length-prefixed representation.
type SignedCommand struct {
	Version   int    `json:"version"`
	KeyID     string `json:"key_id"`
	IssuerID  string `json:"issuer_id"`
	TargetID  string `json:"target_id"`
	CommandID string `json:"command_id"`
	Sequence  uint64 `json:"sequence"`
	IssuedAt  int64  `json:"issued_at"`
	ExpiresAt int64  `json:"expires_at"`
	Action    string `json:"action"`
	Payload   []byte `json:"payload,omitempty"`
	Signature []byte `json:"signature"`
}

func GenerateKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil { return nil, nil, fmt.Errorf("generate Yevqo signing key: %w", err) }
	return pub, priv, nil
}

func KeyID(publicKey ed25519.PublicKey) (string, error) {
	if len(publicKey) != ed25519.PublicKeySize { return "", errors.New("invalid Ed25519 public key") }
	sum := sha256.Sum256(publicKey)
	return hex.EncodeToString(sum[:16]), nil
}

// SignCommand signs an immutable command envelope. Callers must allocate
// monotonically increasing sequence numbers and persist replay state at receiver.
func SignCommand(command SignedCommand, privateKey ed25519.PrivateKey) (SignedCommand, error) {
	if len(privateKey) != ed25519.PrivateKeySize { return SignedCommand{}, errors.New("invalid Ed25519 private key") }
	pub := privateKey.Public().(ed25519.PublicKey)
	keyID, _ := KeyID(pub)
	if command.KeyID == "" { command.KeyID = keyID }
	if command.KeyID != keyID { return SignedCommand{}, errors.New("command key ID does not match signing key") }
	if err := validateCommandFields(command); err != nil { return SignedCommand{}, err }
	command.Version = 1
	command.Payload = append([]byte(nil), command.Payload...)
	command.Signature = ed25519.Sign(privateKey, canonicalCommand(command))
	return command, nil
}

// VerifyCommand validates the envelope, target, key identity, time window and signature.
// It deliberately does not implement replay persistence; callers must reject
// any Sequence/CommandID already accepted and persist acceptance before execution.
func VerifyCommand(command SignedCommand, publicKey ed25519.PublicKey, expectedTarget string, now time.Time) error {
	if len(publicKey) != ed25519.PublicKeySize { return errors.New("invalid trusted command public key") }
	if command.Version != 1 { return fmt.Errorf("unsupported signed command version %d", command.Version) }
	keyID, _ := KeyID(publicKey)
	if command.KeyID != keyID { return errors.New("signed command key ID is not trusted") }
	if command.TargetID != expectedTarget { return errors.New("signed command target does not match this Agent") }
	if err := validateCommandFields(command); err != nil { return err }
	issued := time.Unix(command.IssuedAt, 0)
	expires := time.Unix(command.ExpiresAt, 0)
	if issued.After(now.Add(maxClockSkew)) { return errors.New("signed command was issued in the future") }
	if !expires.After(now) { return errors.New("signed command has expired") }
	if expires.Sub(issued) > maxCommandTTL { return errors.New("signed command validity window is too long") }
	if len(command.Signature) != ed25519.SignatureSize || !ed25519.Verify(publicKey, canonicalCommand(command), command.Signature) {
		return errors.New("signed command signature verification failed")
	}
	return nil
}

func validateCommandFields(command SignedCommand) error {
	if command.IssuerID == "" || command.TargetID == "" || command.CommandID == "" || command.Action == "" {
		return errors.New("signed command issuer, target, ID and action are required")
	}
	if command.Sequence == 0 { return errors.New("signed command sequence must be positive") }
	if command.IssuedAt <= 0 || command.ExpiresAt <= command.IssuedAt { return errors.New("signed command time window is invalid") }
	if len(command.IssuerID) > 128 || len(command.TargetID) > 256 || len(command.CommandID) > 128 || len(command.Action) > 128 {
		return errors.New("signed command field exceeds maximum length")
	}
	if len(command.Payload) > 1<<20 { return errors.New("signed command payload exceeds 1 MiB") }
	return nil
}

func canonicalCommand(command SignedCommand) []byte {
	// Length-prefix every variable-width field to prevent concatenation ambiguity.
	fields := [][]byte{
		[]byte(commandDomain), []byte(command.KeyID), []byte(command.IssuerID),
		[]byte(command.TargetID), []byte(command.CommandID), []byte(command.Action),
		command.Payload,
	}
	size := 4 + 8 + 8
	for _, field := range fields { size += 4 + len(field) }
	out := make([]byte, 0, size)
	var word [8]byte
	binary.BigEndian.PutUint32(word[:4], uint32(command.Version))
	out = append(out, word[:4]...)
	for _, field := range fields {
		binary.BigEndian.PutUint32(word[:4], uint32(len(field)))
		out = append(out, word[:4]...)
		out = append(out, field...)
	}
	binary.BigEndian.PutUint64(word[:], command.Sequence)
	out = append(out, word[:]...)
	binary.BigEndian.PutUint64(word[:], uint64(command.IssuedAt))
	out = append(out, word[:]...)
	binary.BigEndian.PutUint64(word[:], uint64(command.ExpiresAt))
	out = append(out, word[:]...)
	return out
}
