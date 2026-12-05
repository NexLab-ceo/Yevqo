// Package control — серверная часть VELTRIX Dock (Redmi 9).
// Этот файл: WebSocket-хаб для связи с агентами.
package control

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"veltrix/internal/shared"
	"veltrix/internal/trust"
)

const (
	wsWriteWait      = 10 * time.Second
	wsPongWait       = 60 * time.Second
	wsPingPeriod     = 30 * time.Second
	wsMaxMessageSize = 1 << 20
	wsCommandTimeout = 10 * time.Minute
	wsAckTimeout = 3 * time.Second
	wsSendAttempts = 3
)

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" { return true } // native Termux Agent has no browser Origin
		u, err := url.Parse(origin)
		return err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, r.Host)
	},
}

// Hub — реестр подключённых агентов.
type Hub struct {
	mu    sync.RWMutex
	conns map[int64]*AgentConn
}

func NewHub() *Hub {
	return &Hub{conns: make(map[int64]*AgentConn)}
}

func (h *Hub) Add(a *AgentConn) {
	h.mu.Lock()
	previous := h.conns[a.Device.ID]
	h.conns[a.Device.ID] = a
	h.mu.Unlock()
	// A device has one active socket. Close the replaced connection after
	// releasing the hub lock; its deferred cleanup cannot remove the new one.
	if previous != nil && previous != a && previous.ws != nil {
		_ = previous.ws.Close()
	}
}

func (h *Hub) Remove(deviceID int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, deviceID)
}

// RemoveConn prevents an old socket's teardown from removing a newer Agent session.
func (h *Hub) RemoveConn(a *AgentConn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conns[a.Device.ID] != a { return false }
	delete(h.conns, a.Device.ID)
	return true
}

func (h *Hub) Get(deviceID int64) (*AgentConn, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	c, ok := h.conns[deviceID]
	return c, ok
}

func (h *Hub) List() []*AgentConn {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*AgentConn, 0, len(h.conns))
	for _, c := range h.conns {
		out = append(out, c)
	}
	return out
}

// CloseUserConnections revokes live sessions after an Agent token rotation.
func (h *Hub) CloseUserConnections(userID int64) int {
	closed := 0
	for _, conn := range h.List() {
		if conn != nil && conn.Device != nil && conn.Device.UserID == userID && conn.ws != nil {
			_ = conn.ws.Close()
			closed++
		}
	}
	return closed
}

type pendingCommand struct {
	ack chan struct{}
	result chan *shared.Result
}

// AgentConn — одно соединение с агентом.
type AgentConn struct {
	Device    *shared.Device
	ws        *websocket.Conn
	send      chan []byte
	pending   map[string]*pendingCommand
	pendingMu sync.Mutex
	done      chan struct{}
	doneOnce  sync.Once
	hub       *Hub
	db        *DB
	signingPublicKey ed25519.PublicKey
	signingPrivateKey ed25519.PrivateKey
	releaseSigningPublicKey ed25519.PublicKey
	sequence *trust.SequenceCounter
}

func (srv *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("ws upgrade: %v", err)
		return
	}

	conn := &AgentConn{
		ws:      ws,
		send:    make(chan []byte, 32),
		pending: make(map[string]*pendingCommand),
		done:    make(chan struct{}),
		hub:     srv.hub,
		db:      srv.db,
		signingPublicKey: srv.commandSigningPublicKey,
		signingPrivateKey: srv.commandSigningPrivateKey,
		releaseSigningPublicKey: srv.agentReleaseSigningPublicKey,
		sequence: srv.commandSequence,
	}

	go conn.writePump()
	conn.readPump(srv)
}

func (c *AgentConn) readPump(srv *Server) {
	defer func() {
		c.shutdown()
		if c.Device != nil {
			if c.hub.RemoveConn(c) {
				offlineCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				if err := c.db.MarkDeviceOffline(offlineCtx, c.Device.ID); err == nil {
					if alertErr := srv.evaluateDeviceConnectivityAlert(offlineCtx, c.Device.UserID, c.Device.ID, false); alertErr != nil { log.Printf("evaluate device offline alert: %v", alertErr) }
				}
				cancel()
				srv.recordSystemLog(systemLogRecord{Level:"warn", Category:"agent", Source:"agent-connection", Message:"Agent disconnected", UserID:c.Device.UserID, DeviceID:c.Device.ID, Metadata:map[string]interface{}{"hostname":c.Device.Hostname}})
				if srv.logStreams != nil { srv.logStreams.publishAgentStatus(c.Device.UserID, c.Device.ID, "offline") }
			}
		}
		c.ws.Close()
	}()

	c.ws.SetReadLimit(wsMaxMessageSize)
	// Unauthenticated sockets get a short deadline; successful auth extends it
	// to the normal heartbeat window.
	_ = c.ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	c.ws.SetPongHandler(func(string) error {
		_ = c.ws.SetReadDeadline(time.Now().Add(wsPongWait))
		return nil
	})

	for {
		_, msg, err := c.ws.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure) {
				log.Printf("ws read: %v", err)
			}
			return
		}

		var env shared.Envelope
		if err := shared.Unmarshal(msg, &env); err != nil {
			log.Printf("ws unmarshal: %v", err)
			continue
		}

		if c.Device == nil && env.AuthReq == nil { continue }
		switch {
		case env.AuthReq != nil:
			c.handleAuth(srv, env.AuthReq)
		case env.Ack != nil:
			c.handleAck(env.Ack)
		case env.Result != nil:
			c.handleResult(env.Result)
		case env.Event != nil:
			c.handleEvent(srv, env.Event)
		}
	}
}

func (c *AgentConn) writePump() {
	ticker := time.NewTicker(wsPingPeriod)
	defer func() {
		ticker.Stop()
		c.shutdown()
		c.ws.Close()
	}()

	for {
		select {
		case <-c.done:
			return
		case msg, ok := <-c.send:
			_ = c.ws.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if !ok {
				deviceID := int64(0)
				if c.Device != nil { deviceID = c.Device.ID }
				log.Printf("ws write: send channel closed device=%d", deviceID)
				_ = c.ws.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.ws.WriteMessage(websocket.BinaryMessage, msg); err != nil {
				deviceID := int64(0)
				if c.Device != nil { deviceID = c.Device.ID }
				log.Printf("ws write message device=%d: %v", deviceID, err)
				return
			}
		case <-ticker.C:
			_ = c.ws.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := c.ws.WriteMessage(websocket.PingMessage, nil); err != nil {
				deviceID := int64(0)
				if c.Device != nil { deviceID = c.Device.ID }
				log.Printf("ws write ping device=%d: %v", deviceID, err)
				return
			}
		}
	}
}

func (c *AgentConn) handleAuth(srv *Server, req *shared.AuthRequest) {
	ctx := context.Background()

	if c.Device != nil {
		c.sendAuthError("connection is already authenticated")
		return
	}

	user, err := srv.db.UserByDeviceAgentToken(ctx, req.Token, req.DeviceId)
	if err != nil {
		// Backward compatibility for Agents paired before device-scoped credentials.
		user, err = srv.db.UserByAgentToken(ctx, req.Token)
	}
	if err != nil {
		c.sendAuthError("invalid token")
		return
	}

	if user.Status == shared.UserBlocked {
		c.sendAuthError("user is blocked")
		return
	}

	if !containsCapability(req.Capabilities, "command-signature-v1") {
		c.sendAuthError("Agent update required: signed command protocol v1 is mandatory")
		return
	}

	device := &shared.Device{
		UserID:       user.ID,
		DeviceID:     req.DeviceId,
		Hostname:     req.Hostname,
		TailscaleIP:  req.TailscaleIp,
		AgentVersion: req.AgentVersion,
		Platform: req.Platform,
		Architecture: req.Architecture,
		Capabilities: req.Capabilities,
	}
	user.AdminRole = srv.platformAdminRole(ctx, user.ID, user.Username)
	user.IsAdmin = user.AdminRole != ""
	device, err = srv.db.UpsertDevice(ctx, device, user.IsAdmin)
	if err != nil {
		var apiErr *shared.APIError
		if errors.As(err, &apiErr) {
			c.sendAuthError(apiErr.Message)
		} else {
			c.sendAuthError("device registration failed")
		}
		log.Printf("upsert device: %v", err)
		return
	}

	c.Device = device
	_ = c.ws.SetReadDeadline(time.Now().Add(wsPongWait))
	c.hub.Add(c)
	srv.recordSystemLog(systemLogRecord{Level:"info", Category:"agent", Source:"agent-connection", Message:"Agent connected", UserID:device.UserID, DeviceID:device.ID, Metadata:map[string]interface{}{"hostname":device.Hostname,"agent_version":device.AgentVersion,"platform":device.Platform,"architecture":device.Architecture}})
	if alertErr := srv.evaluateDeviceConnectivityAlert(ctx, device.UserID, device.ID, true); alertErr != nil { log.Printf("evaluate device online alert: %v", alertErr) }
	if srv.logStreams != nil { srv.logStreams.publishAgentStatus(device.UserID, device.ID, "online") }

	resp := shared.Envelope{
		AuthResp: &shared.AuthResponse{
			Ok:      true,
			Message: "welcome",
			UserId:  user.ID,
			CommandSigningKeyID: func() string { id, _ := trust.KeyID(c.signingPublicKey); return id }(),
			CommandSigningPublicKey: base64.StdEncoding.EncodeToString(c.signingPublicKey),
			AgentReleaseSigningKeyID: func() string { id, _ := trust.KeyID(c.releaseSigningPublicKey); return id }(),
			AgentReleaseSigningPublicKey: base64.StdEncoding.EncodeToString(c.releaseSigningPublicKey),
		},
	}
	b, _ := shared.Marshal(resp)
	c.send <- b
}

func containsCapability(capabilities []string, wanted string) bool {
	for _, capability := range capabilities { if capability == wanted { return true } }
	return false
}

func (c *AgentConn) sendAuthError(msg string) {
	resp := shared.Envelope{
		AuthResp: &shared.AuthResponse{Ok: false, Message: msg},
	}
	b, _ := shared.Marshal(resp)
	c.send <- b
}

func (c *AgentConn) shutdown() {
	c.doneOnce.Do(func() {
		if c.done != nil { close(c.done) }
		c.pendingMu.Lock()
		pending := c.pending
		c.pending = make(map[string]*pendingCommand)
		c.pendingMu.Unlock()
		for _, command := range pending {
			select { case command.result <- &shared.Result{Ok:false,Message:"Agent disconnected",ErrorCode:"agent_disconnected"}: default: }
		}
	})
}

func (c *AgentConn) handleAck(ack *shared.CommandAck) {
	if ack == nil || ack.Id == "" { return }
	c.pendingMu.Lock()
	if command := c.pending[ack.Id]; command != nil {
		select { case <-command.ack: default: close(command.ack) }
	}
	c.pendingMu.Unlock()
}

func (c *AgentConn) handleResult(res *shared.Result) {
	if res == nil || res.Id == "" { return }
	c.pendingMu.Lock()
	command, ok := c.pending[res.Id]
	if ok {
		delete(c.pending, res.Id)
		select { case <-command.ack: default: close(command.ack) }
	}
	c.pendingMu.Unlock()
	if ok { select { case command.result <- res: default: } }
}

func (c *AgentConn) handleEvent(srv *Server, ev *shared.Event) {
	switch ev.Event {
	case "ping":
		if c.Device != nil {
			_ = srv.db.UpdateUserLastSeen(context.Background(), c.Device.UserID)
			_ = srv.db.UpdateDeviceHeartbeat(context.Background(), c.Device.ID)
		}
	case "log":
		var le shared.LogEvent
		if err := shared.Unmarshal(ev.Payload, &le); err == nil && c.Device != nil {
			log.Printf("[%s/%s] %s", c.Device.Hostname, le.SiteId, le.Line)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second); srv.persistDeploymentLog(ctx, c.Device.ID, le.SiteId, le.Line); cancel()
			if srv.logStreams != nil {
				srv.logStreams.publish(c.Device.UserID, c.Device.ID, le)
			}
		}
	case "system_log":
		var event shared.AgentSystemLogEvent
		if err := shared.Unmarshal(ev.Payload, &event); err == nil && c.Device != nil {
			level := strings.ToLower(strings.TrimSpace(event.Level))
			if level != "debug" && level != "info" && level != "warn" && level != "error" { level = "info" }
			category := strings.ToLower(strings.TrimSpace(event.Category))
			if category == "" || len(category) > 48 || strings.ContainsAny(category, " /\\") { category = "agent" }
			message := strings.TrimSpace(event.Message)
			if message == "" { message = "Agent event" }
			if len(message) > 512 { message = message[:512] }
			metadata := event.Metadata
			if metadata == nil { metadata = map[string]interface{}{} }
			metadata["agent_timestamp"] = event.Timestamp
			metadata["hostname"] = c.Device.Hostname
			requestID, _ := metadata["request_id"].(string)
			delete(metadata, "request_id")
			srv.recordSystemLog(systemLogRecord{Level:level, Category:category, Source:"agent", Message:message, RequestID:requestID, UserID:c.Device.UserID, DeviceID:c.Device.ID, Metadata:metadata})
		}
	case "metrics":
		var metrics shared.MetricsResult
		if err := shared.Unmarshal(ev.Payload, &metrics); err == nil && c.Device != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, dbErr := srv.db.conn.ExecContext(ctx,
				"INSERT INTO device_metrics(device_id,cpu_percent,load_1m,memory_total_bytes,memory_available_bytes,storage_total_bytes,storage_available_bytes,temperature_celsius,captured_at) VALUES(?,?,?,?,?,?,?,?,?)",
				c.Device.ID, metrics.CPUPercent, metrics.Load1m, metrics.MemoryTotalBytes, metrics.MemoryAvailableBytes,
				metrics.StorageTotalBytes, metrics.StorageAvailableBytes, metrics.TemperatureCelsius, metrics.CapturedAt)
			if dbErr == nil {
				if alertErr := srv.evaluateDeviceMetricAlerts(ctx, c.Device.UserID, c.Device.ID, metrics); alertErr != nil { log.Printf("evaluate device metric alerts: %v", alertErr) }
			}
			cancel()
			if dbErr != nil { log.Printf("store pushed metrics: %v", dbErr) }
		}
	case "deployment_job":
		var job shared.DeploymentJobEvent
		if err := shared.Unmarshal(ev.Payload, &job); err == nil && c.Device != nil && validLogSiteID(job.SiteId) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second); srv.persistDeploymentJobEvent(ctx, c.Device.UserID, c.Device.ID, job); cancel()
			if srv.logStreams != nil { srv.logStreams.publishDeployment(c.Device.UserID, c.Device.ID, job) }
		}
	case "status":
		var se shared.StatusEvent
		if err := shared.Unmarshal(ev.Payload, &se); err == nil && c.Device != nil && validLogSiteID(se.SiteId) {
			// Agent status events are asynchronous and may arrive while a connection
			// is being torn down. Never dereference an unauthenticated/disconnected
			// device context, and reject malformed site identifiers before DB writes.
			_ = srv.db.UpdateSiteStatus(
				context.Background(), c.Device.ID, se.SiteId, se.Status, int(se.Pid),
			)
		}
	}
}

func (c *AgentConn) SendCommand(ctx context.Context, action string, payload interface{}) (*shared.Result, error) {
	cmdID, err := GenerateToken(16)
	if err != nil { return nil, err }
	var payloadBytes []byte
	if payload != nil {
		payloadBytes, err = shared.Marshal(payload)
		if err != nil { return nil, fmt.Errorf("marshal payload: %w", err) }
	}
	if c.Device == nil || len(c.signingPrivateKey) != ed25519.PrivateKeySize || c.sequence == nil {
		return nil, fmt.Errorf("signed command identity is unavailable")
	}
	sequence, err := c.sequence.Next()
	if err != nil { return nil, fmt.Errorf("allocate command sequence: %w", err) }
	issuedAt := time.Now().Unix()
	signed, err := trust.SignCommand(trust.SignedCommand{
		IssuerID: fmt.Sprintf("control-plane:%d", c.Device.UserID),
		TargetID: c.Device.DeviceID,
		CommandID: cmdID,
		Sequence: sequence,
		IssuedAt: issuedAt,
		ExpiresAt: issuedAt + 10*60,
		Action: action,
		Payload: payloadBytes,
	}, c.signingPrivateKey)
	if err != nil { return nil, fmt.Errorf("sign command: %w", err) }
	command := &shared.Command{Id:cmdID, Action:action, Payload:payloadBytes, TraceID:systemRequestIDFromContext(ctx),
		SignatureVersion:signed.Version, SigningKeyID:signed.KeyID, IssuerID:signed.IssuerID, TargetID:signed.TargetID,
		Sequence:signed.Sequence, IssuedAt:signed.IssuedAt, ExpiresAt:signed.ExpiresAt, Signature:signed.Signature}
	msg, err := shared.Marshal(shared.Envelope{Command:command})
	if err != nil { return nil, fmt.Errorf("marshal envelope: %w", err) }
	commandTimeout := wsCommandTimeout
	if action == "build_site" || action == "deploy" || action == "rebuild" || action == "rollback_site_release" { commandTimeout = 3 * time.Hour }
	pending := &pendingCommand{ack:make(chan struct{}), result:make(chan *shared.Result, 1)}
	c.pendingMu.Lock()
	c.pending[cmdID] = pending
	c.pendingMu.Unlock()
	defer func() {
		c.pendingMu.Lock()
		if c.pending[cmdID] == pending { delete(c.pending, cmdID) }
		c.pendingMu.Unlock()
	}()

	takeResult := func() (*shared.Result, bool) {
		select {
		case res := <-pending.result:
			if res != nil && res.ErrorCode == "agent_disconnected" {
				return nil, false
			}
			return res, true
		default:
			return nil, false
		}
}

	acknowledged := false
	for attempt := 1; attempt <= wsSendAttempts; attempt++ {
		select { case <-pending.ack: acknowledged = true; default: }
		if acknowledged { break }
		select {
		case c.send <- msg:
		case <-c.done:
			if res, ok := takeResult(); ok { return res, nil }
			return nil, fmt.Errorf("agent disconnected before command delivery")
		case <-ctx.Done():
			if res, ok := takeResult(); ok { return res, nil }
			return nil, ctx.Err()
		case <-time.After(wsWriteWait): return nil, fmt.Errorf("command send queue timeout")
		}
		timer := time.NewTimer(wsAckTimeout)
		select {
		case <-pending.ack:
			acknowledged = true
			if !timer.Stop() { select { case <-timer.C: default: } }
		case <-timer.C:
		case <-c.done:
			if !timer.Stop() { select { case <-timer.C: default: } }
			if res, ok := takeResult(); ok { return res, nil }
			return nil, fmt.Errorf("agent disconnected while waiting for acknowledgement")
		case <-ctx.Done():
			if !timer.Stop() { select { case <-timer.C: default: } }
			if res, ok := takeResult(); ok { return res, nil }
			return nil, ctx.Err()
		}
	}
	// Prefer an already-delivered Result over a generic disconnect/cancellation error.
	if res, ok := takeResult(); ok { return res, nil }
	if !acknowledged { select { case <-pending.ack: acknowledged = true; default: } }
	if !acknowledged { return nil, fmt.Errorf("command delivery failed: no Agent acknowledgement after %d attempts", wsSendAttempts) }

	timer := time.NewTimer(commandTimeout)
	defer timer.Stop()
	select {
	case res := <-pending.result:
		if res != nil && res.ErrorCode == "agent_disconnected" {
			return nil, fmt.Errorf("agent disconnected after acknowledging command")
		}
		return res, nil
	case <-c.done:
		if res, ok := takeResult(); ok { return res, nil }
		return nil, fmt.Errorf("agent disconnected after acknowledging command")
	case <-ctx.Done():
		if res, ok := takeResult(); ok { return res, nil }
		return nil, ctx.Err()
	case <-timer.C:
		if res, ok := takeResult(); ok { return res, nil }
		return nil, fmt.Errorf("command execution timeout: %s (Agent acknowledged delivery)", action)
	}
}

func (srv *Server) OnlineDevices() []map[string]interface{} {
	conns := srv.hub.List()
	out := make([]map[string]interface{}, 0, len(conns))
	for _, c := range conns {
		if c.Device == nil {
			continue
		}
		out = append(out, map[string]interface{}{
			"id":        c.Device.ID,
			"device_id": c.Device.DeviceID,
			"hostname":  c.Device.Hostname,
			"tailscale": c.Device.TailscaleIP,
			"user_id":   c.Device.UserID,
		})
	}
	return out
}
