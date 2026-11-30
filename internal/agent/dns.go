package agent

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

// newAgentNetDialer reads Termux's resolver configuration instead of allowing
// Go to fall back to Android's unusable [::1]:53 resolver endpoint.
func newAgentNetDialer() *net.Dialer {
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			servers := agentDNSServers()
			if len(servers) > 0 {
				address = net.JoinHostPort(servers[0], "53")
			}
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, address)
		},
	}
	return &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Resolver: resolver}
}

func agentDNSServers() []string {
	prefix := strings.TrimSpace(os.Getenv("PREFIX"))
	if prefix != "" {
		if servers := agentDNSServersFrom(prefix + "/etc/resolv.conf"); len(servers) > 0 {
			return servers
		}
	}
	return agentDNSServersFrom("/etc/resolv.conf")
}

func agentDNSServersFrom(paths ...string) []string {
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil { continue }
		servers := parseAgentResolverConfig(file)
		_ = file.Close()
		if len(servers) > 0 { return servers }
	}
	return nil
}

func parseAgentResolverConfig(reader io.Reader) []string {
	var servers []string
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		fields := strings.Fields(strings.SplitN(scanner.Text(), "#", 2)[0])
		if len(fields) < 2 || fields[0] != "nameserver" { continue }
		ip := net.ParseIP(fields[1])
		if ip == nil { continue }
		servers = append(servers, ip.String())
	}
	return servers
}
