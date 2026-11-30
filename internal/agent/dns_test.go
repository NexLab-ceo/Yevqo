package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseAgentResolverConfig(t *testing.T) {
	got := parseAgentResolverConfig(strings.NewReader("# comment\nnameserver 127.0.0.1\nnameserver 2001:4860:4860::8888 # google\nsearch local\nnameserver invalid\n"))
	if len(got) != 2 || got[0] != "127.0.0.1" || got[1] != "2001:4860:4860::8888" {
		t.Fatalf("unexpected DNS servers: %#v", got)
	}
}

func TestAgentDNSServersPreferTermuxPrefix(t *testing.T) {
	prefix := t.TempDir()
	resolverDir := filepath.Join(prefix, "etc")
	if err := os.MkdirAll(resolverDir, 0o755); err != nil {
		t.Fatal(err)
	}
	resolverPath := filepath.Join(resolverDir, "resolv.conf")
	if err := os.WriteFile(resolverPath, []byte("nameserver 8.8.8.8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PREFIX", prefix)

	got := agentDNSServers()
	if len(got) != 1 || got[0] != "8.8.8.8" {
		t.Fatalf("expected Termux DNS server 8.8.8.8, got %#v", got)
	}
}
