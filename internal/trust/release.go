package trust

import (
 "crypto/ed25519"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "fmt"
 "regexp"
 "strconv"
 "strings"
 "time"
)

const releaseManifestDomain = "yevqo:agent-release:v1"

var releaseVersionPattern = regexp.MustCompile(`^[0-9][A-Za-z0-9.+:~_-]{0,63}$`)
var releaseFilenamePattern = regexp.MustCompile(`^yevqo_[0-9][A-Za-z0-9.+:~_-]{0,63}_aarch64[.]deb$`)

// ReleaseManifest authenticates the exact Agent package published by one
// Control Plane. Its signing key is separate from the command-signing key.
type ReleaseManifest struct {
 Product string `json:"product"`
 Version string `json:"version"`
 Filename string `json:"filename"`
 Architecture string `json:"architecture"`
 SHA256 string `json:"sha256"`
 Size int64 `json:"size"`
 PublishedAt time.Time `json:"published_at"`
 KeyID string `json:"key_id"`
 Signature []byte `json:"signature"`
}

func SignReleaseManifest(manifest ReleaseManifest, privateKey ed25519.PrivateKey) (ReleaseManifest, error) {
 if len(privateKey) != ed25519.PrivateKeySize { return ReleaseManifest{}, errors.New("invalid Agent release signing key") }
 publicKey := privateKey.Public().(ed25519.PublicKey)
 keyID, _ := KeyID(publicKey)
 if manifest.KeyID == "" { manifest.KeyID = keyID }
 if manifest.KeyID != keyID { return ReleaseManifest{}, errors.New("Agent release key ID does not match signing key") }
 if err := validateReleaseManifest(manifest); err != nil { return ReleaseManifest{}, err }
 manifest.Signature = ed25519.Sign(privateKey, canonicalReleaseManifest(manifest))
 return manifest, nil
}

func VerifyReleaseManifest(manifest ReleaseManifest, publicKey ed25519.PublicKey) error {
 if len(publicKey) != ed25519.PublicKeySize { return errors.New("invalid trusted Agent release key") }
 keyID, _ := KeyID(publicKey)
 if manifest.KeyID != keyID { return errors.New("Agent release manifest key ID is not trusted") }
 if err := validateReleaseManifest(manifest); err != nil { return err }
 if len(manifest.Signature) != ed25519.SignatureSize || !ed25519.Verify(publicKey, canonicalReleaseManifest(manifest), manifest.Signature) {
  return errors.New("Agent release manifest signature verification failed")
 }
 return nil
}

func validateReleaseManifest(m ReleaseManifest) error {
 if m.Product != "yevqo-agent" { return errors.New("unsupported release product") }
 if !releaseVersionPattern.MatchString(m.Version) || !releaseFilenamePattern.MatchString(m.Filename) || m.Filename != "yevqo_"+m.Version+"_aarch64.deb" {
  return errors.New("invalid Agent release version or filename")
 }
 if m.Architecture != "aarch64" { return errors.New("unsupported Agent release architecture") }
 if len(m.SHA256) != 64 { return errors.New("invalid Agent release SHA-256") }
 if _, err := hex.DecodeString(m.SHA256); err != nil || strings.ToLower(m.SHA256) != m.SHA256 { return errors.New("invalid Agent release SHA-256") }
 if m.Size <= 0 || m.Size > 90<<20 { return errors.New("invalid Agent release package size") }
 if m.PublishedAt.IsZero() { return errors.New("Agent release publication time is required") }
 if m.PublishedAt.After(time.Now().Add(5*time.Minute)) { return errors.New("Agent release publication time is in the future") }
 return nil
}

func canonicalReleaseManifest(m ReleaseManifest) []byte {
 // All fields are constrained to newline-safe formats; the digest and
 // package identity are included verbatim to make the signed bytes stable.
 return []byte(strings.Join([]string{
  releaseManifestDomain, m.Product, m.Version, m.Filename, m.Architecture,
  m.SHA256, strconv.FormatInt(m.Size, 10), m.PublishedAt.UTC().Format(time.RFC3339Nano), m.KeyID, "",
 }, "\n"))
}

func ReleaseManifestDigest(m ReleaseManifest) string {
 sum := sha256.Sum256(canonicalReleaseManifest(m))
 return hex.EncodeToString(sum[:])
}

var _ = fmt.Sprintf
