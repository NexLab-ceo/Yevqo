package trust

import (
	"testing"
	"time"
)

func testSignedCommand(t *testing.T) (SignedCommand, []byte, time.Time) {
	t.Helper()
	pub, priv, err := GenerateKeyPair()
	if err != nil { t.Fatal(err) }
	keyID, err := KeyID(pub)
	if err != nil { t.Fatal(err) }
	now := time.Unix(1_800_000_000, 0)
	command, err := SignCommand(SignedCommand{
		KeyID:keyID, IssuerID:"control-plane-1", TargetID:"agent-7",
		CommandID:"cmd-123", Sequence:1, IssuedAt:now.Unix(),
		ExpiresAt:now.Add(2*time.Minute).Unix(), Action:"restart_site",
		Payload:[]byte(`{"site_id":"7"}`),
	}, priv)
	if err != nil { t.Fatal(err) }
	return command, pub, now
}

func TestSignedCommandRoundTrip(t *testing.T) {
	command, pub, now := testSignedCommand(t)
	if err := VerifyCommand(command, pub, "agent-7", now); err != nil {
		t.Fatalf("valid command rejected: %v", err)
	}
}

func TestSignedCommandRejectsTampering(t *testing.T) {
	tests := []struct{name string; mutate func(*SignedCommand)}{
		{"target", func(c *SignedCommand){ c.TargetID = "agent-8" }},
		{"command ID", func(c *SignedCommand){ c.CommandID = "cmd-other" }},
		{"action", func(c *SignedCommand){ c.Action = "delete_site" }},
		{"payload", func(c *SignedCommand){ c.Payload = []byte(`{"site_id":"8"}`) }},
		{"sequence", func(c *SignedCommand){ c.Sequence++ }},
		{"expiry", func(c *SignedCommand){ c.ExpiresAt++ }},
		{"issuer", func(c *SignedCommand){ c.IssuerID = "attacker" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			command, pub, now := testSignedCommand(t)
			test.mutate(&command)
			if err := VerifyCommand(command, pub, "agent-7", now); err == nil {
				t.Fatal("tampered command was accepted")
			}
		})
	}
}

func TestSignedCommandRejectsWrongTargetAndKey(t *testing.T) {
	command, pub, now := testSignedCommand(t)
	if err := VerifyCommand(command, pub, "different-agent", now); err == nil {
		t.Fatal("command for another Agent was accepted")
	}
	other, _, err := GenerateKeyPair()
	if err != nil { t.Fatal(err) }
	if err := VerifyCommand(command, other, "agent-7", now); err == nil {
		t.Fatal("command signed by an untrusted key was accepted")
	}
}

func TestSignedCommandRejectsExpiredFutureAndLongWindow(t *testing.T) {
	command, pub, now := testSignedCommand(t)
	if err := VerifyCommand(command, pub, "agent-7", now.Add(3*time.Minute)); err == nil {
		t.Fatal("expired command was accepted")
	}
	command, pub, now = testSignedCommand(t)
	command.IssuedAt = now.Add(time.Hour).Unix()
	command.ExpiresAt = now.Add(time.Hour+time.Minute).Unix()
	if err := VerifyCommand(command, pub, "agent-7", now); err == nil {
		t.Fatal("future command was accepted")
	}
	command, pub, now = testSignedCommand(t)
	command.ExpiresAt = now.Add(20*time.Minute).Unix()
	if err := VerifyCommand(command, pub, "agent-7", now); err == nil {
		t.Fatal("long-lived command was accepted")
	}
}

func TestSignedCommandRejectsMalformedEnvelope(t *testing.T) {
	command, pub, now := testSignedCommand(t)
	command.Signature = nil
	if err := VerifyCommand(command, pub, "agent-7", now); err == nil {
		t.Fatal("unsigned command was accepted")
	}
	command, pub, now = testSignedCommand(t)
	command.Sequence = 0
	if err := VerifyCommand(command, pub, "agent-7", now); err == nil {
		t.Fatal("zero sequence was accepted")
	}
}
