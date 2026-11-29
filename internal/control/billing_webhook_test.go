package control

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestBillingSignatureValid(t *testing.T) {
	secret := "01234567890123456789012345678901"
	timestamp := "1795948800"
	body := []byte(`{"event_id":"evt_1"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp + "."))
	_, _ = mac.Write(body)
	signature := hex.EncodeToString(mac.Sum(nil))
	if !billingSignatureValid(secret, timestamp, body, signature) { t.Fatal("expected valid signature") }
	if billingSignatureValid(secret, timestamp, append(body, ' '), signature) { t.Fatal("signature must cover exact raw body") }
	if billingSignatureValid(secret, timestamp, body, "00") { t.Fatal("invalid signature accepted") }
}
