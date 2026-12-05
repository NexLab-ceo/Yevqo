// Package agent — часть VELTRIX Dock, которая работает на телефонах пользователей.
// Этот файл: WebSocket-клиент (подключение к серверу, приём команд, отправка ответов).
package agent

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"net/http"
	"os"
	"path/filepath"
	"os/exec"
	"runtime"
	"sync"
	"time"
	"strings"

	"github.com/gorilla/websocket"
	"veltrix/internal/shared"
	"veltrix/internal/trust"
)

func detectAgentCapabilities() []string {
	// Report only capabilities that are actually installed on this device.
	// Docker is intentionally excluded: Termux is not treated as a Docker host.
	checks := []struct{ name, binary string }{
		{"git", "git"}, {"php", "php"}, {"nodejs", "node"},
		{"npm", "npm"}, {"go", "go"}, {"composer", "composer"},
		{"python", "python"}, {"python3", "python3"},
	}
	capabilities := make([]string, 0, len(checks)+1)
	capabilities = append(capabilities, "android-local-process")
	for _, check := range checks {
		if _, err := exec.LookPath(check.binary); err == nil {
			capabilities = append(capabilities, check.name)
		}
	}
	return capabilities
}

const (
	Version        = "1.0.0"
	ReconnectDelay = 5 * time.Second
	WriteWait      = 10 * time.Second
	PongWait       = 60 * time.Second
	PingPeriod     = 30 * time.Second
	MaxMessageSize = 1 << 20
)

// Client — WebSocket-клиент агента.
type commandExecution struct {
	done chan struct{}
	result *shared.Result
	origin *websocket.Conn
	waiters map[*websocket.Conn]struct{}
}

type Client struct {
	cfg     *Config
	handler *CommandHandler
	pendingSystemLogs []shared.AgentSystemLogEvent

	ws      *websocket.Conn
	send    chan []byte
	mu      sync.Mutex
	writeMu sync.Mutex
	closed  bool

	commandMu sync.Mutex
	commandResults map[string]*commandExecution
	commandOrder []string
	commandPublicKey ed25519.PublicKey
	releaseSigningPublicKey ed25519.PublicKey
	replayGuard *trust.ReplayGuard
}

// NewClient создаёт клиент.
func NewClient(cfg *Config) *Client {
	client := &Client{
		cfg:     cfg,
		handler: NewCommandHandler(cfg),
		send:    make(chan []byte, 32),
		commandResults: make(map[string]*commandExecution),
	}
	client.handler.processes.SetLogEmitter(func(siteID, line string) {
		if err := client.SendEvent("log", shared.LogEvent{SiteId: siteID, Line: line}); err != nil && err.Error() != "not connected" {
			log.Printf("stream site log: %v", err)
		}
	})
	client.handler.processes.SetStatusEmitter(func(siteID, status string, pid int) {
		if err := client.SendEvent("status", shared.StatusEvent{SiteId: siteID, Status: status, Pid: uint32(max(pid, 0))}); err != nil && err.Error() != "not connected" {
			log.Printf("stream site status: %v", err)
		}
	})
	client.handler.processes.SetDeploymentEmitter(func(event shared.DeploymentJobEvent) {
		if err := client.SendEvent("deployment_job", event); err != nil && err.Error() != "not connected" {
			log.Printf("stream deployment job: %v", err)
		}
	})
	return client
}


var agentSensitiveLogPattern = regexp.MustCompile(`(?i)(token|secret|password|authorization|private[_ -]?key|client_secret|access_token|refresh_token|code)(["']?\s*[:=]\s*["']?)[^"'\s&,;]+`)
var agentBearerPattern = regexp.MustCompile(`(?i)bearer\s+[a-z0-9._~+/-]+=*`)

type agentLogForwarder struct { client *Client }

func (w agentLogForwarder) Write(p []byte) (int, error) {
	line := strings.TrimSpace(string(p))
	if line == "" { return len(p), nil }
	level := "info"
	lower := strings.ToLower(line)
	if strings.Contains(lower, "warning") || strings.Contains(lower, "warn:") { level = "warn" }
	if strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "failure") { level = "error" }
	if level != "info" {
		line = agentSensitiveLogPattern.ReplaceAllString(line, "$1$2[REDACTED]")
		line = agentBearerPattern.ReplaceAllString(line, "Bearer [REDACTED]")
		if len(line) > 512 { line = line[:512] }
		w.client.emitSystemLog(level, "agent-runtime", "Agent runtime: "+line, nil)
	}
	return len(p), nil
}

// ForwardLogs mirrors Agent warnings/errors to the Control Plane while preserving
// the existing stderr and private-file log destinations.
func (c *Client) ForwardLogs(previous io.Writer) {
	if previous == nil { previous = io.Discard }
	log.SetOutput(io.MultiWriter(previous, agentLogForwarder{client:c}))
}

// Run — главный цикл. Подключается, переподключается при обрыве.
func (c *Client) Run(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err := c.connect(ctx); err != nil {
			log.Printf("connection failed: %v (retry in %s)", err, ReconnectDelay)
			if !waitReconnect(ctx) { return ctx.Err() }
			continue
		}

		c.runSession(ctx)

		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return nil
		}

		log.Printf("connection lost, reconnecting in %s...", ReconnectDelay)
		c.queueSystemLog("warn", "connection", "Agent connection was lost", map[string]interface{}{"retry_after_seconds": int(ReconnectDelay.Seconds())})
		if !waitReconnect(ctx) { return ctx.Err() }
	}
}

func waitReconnect(ctx context.Context) bool {
	timer := time.NewTimer(ReconnectDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// Stop останавливает клиент.
func (c *Client) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.ws != nil {
		_ = c.ws.Close()
	}
}

// ============================================================
// CONNECT
// ============================================================

func agentTrustDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil { return "", err }
	return filepath.Join(base, "yevqo", "agent"), nil
}


func (c *Client) connect(ctx context.Context) error {
	if c.cfg.ServerURL == "" {
		return errors.New("server_url is empty (edit agent.json)")
	}
	if c.cfg.Token == "" {
		return errors.New("token is empty (edit agent.json)")
	}

	netDialer := newAgentNetDialer()
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		TLSClientConfig:  &tls.Config{InsecureSkipVerify: false},
		NetDialContext:   netDialer.DialContext,
	}

	log.Printf("connecting to %s...", c.cfg.ServerURL)
	ws, _, err := dialer.DialContext(ctx, c.cfg.ServerURL, http.Header{})
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}

	c.mu.Lock()
	c.ws = ws
	c.mu.Unlock()

	// A failed handshake must not leave a socket behind while Run retries.
	authenticated := false
	defer func() {
		if authenticated {
			return
		}
		_ = ws.Close()
		c.mu.Lock()
		if c.ws == ws {
			c.ws = nil
		}
		c.mu.Unlock()
	}()

	ws.SetReadLimit(MaxMessageSize)
	_ = ws.SetReadDeadline(time.Now().Add(PongWait))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(PongWait))
	})

	tailscaleIP, err := GetTailscaleIP()
	if err != nil {
		log.Printf("warning: tailscale: %v", err)
	}

	// Отправляем AuthRequest.
	authEnv := shared.Envelope{
		AuthReq: &shared.AuthRequest{
			Token:        c.cfg.Token,
			DeviceId:     c.cfg.DeviceID,
			Hostname:     c.cfg.resolveHostname(),
			TailscaleIp:  tailscaleIP,
			AgentVersion: Version,
			Platform: runtime.GOOS,
			Architecture: runtime.GOARCH,
			Capabilities: append(detectAgentCapabilities(), "command-signature-v1"),
		},
	}

	msg, err := shared.Marshal(authEnv)
	if err != nil {
		return fmt.Errorf("marshal auth: %w", err)
	}

	c.writeMu.Lock()
	_ = ws.SetWriteDeadline(time.Now().Add(WriteWait))
	err = ws.WriteMessage(websocket.BinaryMessage, msg)
	c.writeMu.Unlock()
	if err != nil {
		return fmt.Errorf("write auth: %w", err)
	}

	// Ждём AuthResponse.
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, respBytes, err := ws.ReadMessage()
	if err != nil {
		return fmt.Errorf("read auth response: %w", err)
	}

	var respEnv shared.Envelope
	if err := shared.Unmarshal(respBytes, &respEnv); err != nil {
		return fmt.Errorf("unmarshal auth response: %w", err)
	}

	if respEnv.AuthResp == nil {
		return errors.New("expected auth response")
	}

	if !respEnv.AuthResp.Ok {
		return fmt.Errorf("auth rejected: %s", respEnv.AuthResp.Message)
	}

	trustDir, err := agentTrustDir()
	if err != nil { return fmt.Errorf("resolve private Agent trust directory: %w", err) }
	publicKeyBytes, err := base64.StdEncoding.DecodeString(respEnv.AuthResp.CommandSigningPublicKey)
	if err != nil || len(publicKeyBytes) != ed25519.PublicKeySize {
		return errors.New("Control Plane did not provide a valid command signing key")
	}
	publicKey := ed25519.PublicKey(publicKeyBytes)
	keyID, err := trust.PinPublicKey(filepath.Join(trustDir, "control-plane-key.json"), publicKey)
	if err != nil { return fmt.Errorf("verify Control Plane identity: %w", err) }
	if respEnv.AuthResp.CommandSigningKeyID == "" || respEnv.AuthResp.CommandSigningKeyID != keyID {
		return errors.New("Control Plane command signing key ID mismatch")
	}
	replayGuard, err := trust.OpenReplayGuard(filepath.Join(trustDir, "command-replay.json"))
	if err != nil { return fmt.Errorf("open command replay protection: %w", err) }
	c.commandPublicKey = publicKey
	c.replayGuard = replayGuard

	releasePublicKeyBytes, err := base64.StdEncoding.DecodeString(respEnv.AuthResp.AgentReleaseSigningPublicKey)
	if err != nil || len(releasePublicKeyBytes) != ed25519.PublicKeySize {
		return errors.New("Control Plane did not provide a valid Agent release signing key")
	}
	releasePublicKey := ed25519.PublicKey(releasePublicKeyBytes)
	releaseKeyID, err := trust.PinPublicKey(filepath.Join(trustDir, "agent-release-key.json"), releasePublicKey)
	if err != nil { return fmt.Errorf("verify Agent release signing identity: %w", err) }
	if respEnv.AuthResp.AgentReleaseSigningKeyID == "" || respEnv.AuthResp.AgentReleaseSigningKeyID != releaseKeyID {
		return errors.New("Agent release signing key ID mismatch")
	}
	c.releaseSigningPublicKey = releasePublicKey

	// The short deadline above is only for the authentication handshake.
	// Restore the heartbeat deadline before the long-lived session starts.
	_ = ws.SetReadDeadline(time.Now().Add(PongWait))
	authenticated = true
	log.Printf("authenticated as user %d", respEnv.AuthResp.UserId)
	c.flushSystemLogs()
	c.emitSystemLog("info", "connection", "Agent connected and authenticated", map[string]interface{}{"agent_version": Version, "platform": runtime.GOOS, "architecture": runtime.GOARCH})
	return nil
}

// ============================================================
// SESSION
// ============================================================

func (c *Client) runSession(ctx context.Context) {
	done := make(chan struct{})
	sessionCtx, cancelSession := context.WithCancel(ctx)
	defer cancelSession()
	c.mu.Lock()
	ws := c.ws
	c.mu.Unlock()
	if ws == nil { return }
	var once sync.Once
	stop := func() {
		once.Do(func() { close(done) })
	}

	go func() {
		defer stop()
		c.writePump(done, ws)
	}()

	go func() {
		defer stop()
		c.readPump(sessionCtx, ws)
	}()

	go c.metricsPump(sessionCtx, done, ws)
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-done:
		}
	}()

	<-done

	c.mu.Lock()
	_ = ws.Close()
	if c.ws == ws { c.ws = nil }
	c.mu.Unlock()
	c.forgetSession(ws)
}

// forgetSession drops result-replay references to a WebSocket after its session ends.
func (c *Client) forgetSession(ws *websocket.Conn) {
	if ws == nil { return }
	c.commandMu.Lock()
	defer c.commandMu.Unlock()
	for _, execution := range c.commandResults {
		if execution != nil && execution.waiters != nil {
			delete(execution.waiters, ws)
		}
	}
}

// readPump читает сообщения от сервера.
func (c *Client) readPump(ctx context.Context, ws *websocket.Conn) {
	defer ws.Close()

	for {
		_, msg, err := ws.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				log.Printf("read: %v", err)
			}
			return
		}

		var env shared.Envelope
		if err := shared.Unmarshal(msg, &env); err != nil {
			log.Printf("unmarshal: %v", err)
			continue
		}

		if env.Command != nil {
			go c.handleCommand(ctx, ws, env.Command)
		}
	}
}

// writePump пишет сообщения серверу.
func (c *Client) writePump(done <-chan struct{}, ws *websocket.Conn) {
	ticker := time.NewTicker(PingPeriod)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-ticker.C:
		}
		c.writeMu.Lock()
		_ = ws.SetWriteDeadline(time.Now().Add(WriteWait))
		pingPayload, _ := shared.Marshal(shared.Envelope{Event: &shared.Event{Event: "ping"}})
		if err := ws.WriteMessage(websocket.BinaryMessage, pingPayload); err != nil {
			c.writeMu.Unlock()
			log.Printf("write heartbeat device=%s: %v", c.cfg.DeviceID, err)
			return
		}
		if err := ws.WriteMessage(websocket.PingMessage, nil); err != nil {
			c.writeMu.Unlock()
			log.Printf("write ping device=%s: %v", c.cfg.DeviceID, err)
			return
		}
		c.writeMu.Unlock()
	}
}

// ============================================================
// ОБРАБОТКА КОМАНД
// ============================================================

func (c *Client) sendEnvelope(ws *websocket.Conn, env *shared.Envelope) error {
	msg, err := shared.Marshal(env)
	if err != nil { return fmt.Errorf("marshal websocket envelope: %w", err) }
	if ws == nil { return errors.New("not connected") }
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = ws.SetWriteDeadline(time.Now().Add(WriteWait))
	return ws.WriteMessage(websocket.BinaryMessage, msg)
}

func (c *Client) sendCommandResult(ws *websocket.Conn, result *shared.Result) {
	if err := c.sendEnvelope(ws, &shared.Envelope{Result:result}); err != nil {
		log.Printf("write command result id=%s: %v", result.Id, err)
	}
}

func (c *Client) beginCommand(id string, ws *websocket.Conn) (*commandExecution, bool, *shared.Result) {
	c.commandMu.Lock()
	defer c.commandMu.Unlock()

	if existing := c.commandResults[id]; existing != nil {
		select {
		case <-existing.done:
			return existing, false, existing.result
		default:
			if ws != nil && ws != existing.origin {
				existing.waiters[ws] = struct{}{}
			}
			return existing, false, nil
		}
	}

	execution := &commandExecution{
		done: make(chan struct{}),
		origin: ws,
		waiters: make(map[*websocket.Conn]struct{}),
	}
	c.commandResults[id] = execution
	c.commandOrder = append(c.commandOrder, id)
	for len(c.commandOrder) > 256 {
		removed := false
		for i, oldID := range c.commandOrder {
			old := c.commandResults[oldID]
			if old == nil {
				c.commandOrder = append(c.commandOrder[:i], c.commandOrder[i+1:]...)
				removed = true
				break
			}
			select {
			case <-old.done:
				delete(c.commandResults, oldID)
				c.commandOrder = append(c.commandOrder[:i], c.commandOrder[i+1:]...)
				removed = true
			default:
			}
			if removed { break }
		}
		if !removed { break }
	}
	return execution, true, nil
}

func (c *Client) completeCommand(execution *commandExecution, result *shared.Result) map[*websocket.Conn]struct{} {
	c.commandMu.Lock()
	defer c.commandMu.Unlock()
	execution.result = result
	close(execution.done)
	waiters := execution.waiters
	execution.waiters = nil
	return waiters
}

func (c *Client) executeCommand(cmd *shared.Command) (result *shared.Result) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("command handler panic id=%s action=%s", cmd.Id, cmd.Action)
			result = &shared.Result{
				Ok:        false,
				Message:   "Agent command handler panicked",
				ErrorCode: "agent_command_panic",
			}
		}
	}()
	if c.handler == nil {
		return &shared.Result{Ok: false, Message: "Agent command handler is unavailable", ErrorCode: "agent_handler_unavailable"}
	}
	return c.handler.HandleCommand(cmd)
}

func (c *Client) handleCommand(ctx context.Context, ws *websocket.Conn, cmd *shared.Command) {
	if cmd == nil || cmd.Id == "" { return }
	if len(c.commandPublicKey) != ed25519.PublicKeySize || c.replayGuard == nil {
		log.Printf("reject unsigned command id=%s: command trust is not initialized", cmd.Id)
		_ = ws.Close()
		return
	}
	signed := trust.SignedCommand{Version:cmd.SignatureVersion, KeyID:cmd.SigningKeyID, IssuerID:cmd.IssuerID,
		TargetID:cmd.TargetID, CommandID:cmd.Id, Sequence:cmd.Sequence, IssuedAt:cmd.IssuedAt,
		ExpiresAt:cmd.ExpiresAt, Action:cmd.Action, Payload:cmd.Payload, Signature:cmd.Signature}
	if err := trust.VerifyCommand(signed, c.commandPublicKey, c.cfg.DeviceID, time.Now()); err != nil {
		log.Printf("reject command id=%s: signature verification failed: %v", cmd.Id, err)
		_ = ws.Close()
		return
	}
	// Register the command before touching replay state. A retransmission on
	// this live process is handled by the in-memory deduplicator; after a process
	// restart, the durable replay guard rejects it and prevents re-execution.
	execution, shouldExecute, cachedResult := c.beginCommand(cmd.Id, ws)
	if !shouldExecute {
		if err := c.sendEnvelope(ws, &shared.Envelope{Ack:&shared.CommandAck{Id:cmd.Id}}); err != nil {
			log.Printf("write duplicate command ack id=%s: %v", cmd.Id, err)
		}
		if cachedResult != nil { c.sendCommandResult(ws, cachedResult) }
		return
	}
	if err := c.replayGuard.Accept(signed); err != nil {
		log.Printf("reject command id=%s: replay protection failed: %v", cmd.Id, err)
		result := &shared.Result{Id:cmd.Id, Ok:false, Message:"Command replay rejected; it will not be executed", ErrorCode:"command_replay"}
		waiters := c.completeCommand(execution, result)
		c.sendCommandResult(ws, result)
		for waiter := range waiters { c.sendCommandResult(waiter, result) }
		return
	}
	// ACK is sent only after the replay watermark is durably persisted.
	if err := c.sendEnvelope(ws, &shared.Envelope{Ack:&shared.CommandAck{Id:cmd.Id}}); err != nil {
		log.Printf("write command ack id=%s: %v", cmd.Id, err)
	}

	result := c.executeCommand(cmd)
	if result == nil { result = &shared.Result{Ok:false, Message:"Agent returned an empty command result"} }
	result.Id = cmd.Id
	waiters := c.completeCommand(execution, result)
	c.sendCommandResult(ws, result)
	for waiter := range waiters {
		c.sendCommandResult(waiter, result)
	}

	ok := result.Ok
	log.Printf("command %s done: ok=%v", cmd.Id, ok)
	level := "info"
	if !ok { level = "error" }
	details := map[string]interface{}{"command_id": cmd.Id, "action": cmd.Action}
	if cmd.TraceID != "" { details["request_id"] = cmd.TraceID }
	if !ok && result.Message != "" { details["cause"] = result.Message }
	message := "Agent command completed"
	if level == "error" { message = "Agent command failed" }
	category := "command"
	switch {
	case strings.HasPrefix(cmd.Action, "build"), strings.Contains(cmd.Action, "build_history"), strings.Contains(cmd.Action, "build_artifact"): category = "builds"
	case strings.Contains(cmd.Action, "deploy"), strings.Contains(cmd.Action, "rollback"), strings.Contains(cmd.Action, "release"): category = "deployments"
	case strings.Contains(cmd.Action, "database"): category = "database"
	case strings.Contains(cmd.Action, "backup"): category = "backups"
	}
	entry := shared.AgentSystemLogEvent{Level: level, Category: category, Source: "agent", Message: message, Timestamp: time.Now().UTC(), Metadata: details}
	if err := c.sendEventTo(ws, "system_log", entry); err != nil {
		c.queueSystemLog(level, category, message, details)
	}
}

// ============================================================
// ОТПРАВКА СОБЫТИЙ
// ============================================================

// SendEvent отправляет событие серверу (например, лог или ping).
func (c *Client) SendEvent(event string, payload interface{}) error {
	c.mu.Lock()
	ws := c.ws
	c.mu.Unlock()
	return c.sendEventTo(ws, event, payload)
}

func (c *Client) sendEventTo(ws *websocket.Conn, event string, payload interface{}) error {
	payloadBytes, err := shared.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal event payload: %w", err)
	}

	env := shared.Envelope{
		Event: &shared.Event{
			Event:   event,
			Payload: payloadBytes,
		},
	}

	msg, err := shared.Marshal(env)
	if err != nil {
		return fmt.Errorf("marshal envelope: %w", err)
	}

	if ws == nil {
		return errors.New("not connected")
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = ws.SetWriteDeadline(time.Now().Add(WriteWait))
	return ws.WriteMessage(websocket.BinaryMessage, msg)
}



func (c *Client) queueSystemLog(level, category, message string, metadata map[string]interface{}) {
	entry := shared.AgentSystemLogEvent{Level: level, Category: category, Source: "agent", Message: message, Timestamp: time.Now().UTC(), Metadata: metadata}
	c.mu.Lock()
	if len(c.pendingSystemLogs) >= 100 { c.pendingSystemLogs = c.pendingSystemLogs[1:] }
	c.pendingSystemLogs = append(c.pendingSystemLogs, entry)
	c.mu.Unlock()
}

func (c *Client) emitSystemLog(level, category, message string, metadata map[string]interface{}) {
	entry := shared.AgentSystemLogEvent{Level: level, Category: category, Source: "agent", Message: message, Timestamp: time.Now().UTC(), Metadata: metadata}
	if err := c.SendEvent("system_log", entry); err != nil { c.queueSystemLog(level, category, message, metadata) }
}

func (c *Client) flushSystemLogs() {
	c.mu.Lock()
	pending := append([]shared.AgentSystemLogEvent(nil), c.pendingSystemLogs...)
	c.pendingSystemLogs = nil
	c.mu.Unlock()
	for i, entry := range pending {
		if err := c.SendEvent("system_log", entry); err != nil {
			c.mu.Lock()
			c.pendingSystemLogs = append(pending[i:], c.pendingSystemLogs...)
			if len(c.pendingSystemLogs) > 100 { c.pendingSystemLogs = c.pendingSystemLogs[len(c.pendingSystemLogs)-100:] }
			c.mu.Unlock()
			return
		}
	}
}

// metricsPump periodically pushes device metrics to the Control Plane.
func (c *Client) metricsPump(ctx context.Context, done <-chan struct{}, ws *websocket.Conn) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			metrics, err := collectMetrics(c.cfg.DataRoot)
			if err != nil {
				log.Printf("metrics collection: %v", err)
				continue
			}
			if err := c.sendEventTo(ws, "metrics", metrics); err != nil {
				log.Printf("metrics push: %v", err)
				return
			}
		}
	}
}
