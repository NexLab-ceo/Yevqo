package agent

import (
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
	t.Setenv("PREFIX", t.TempDir())
	if got := agentDNSServers(); len(got) != 0 {
		t.Fatalf("expected no configured DNS servers, got %#v", got)
	}
}
