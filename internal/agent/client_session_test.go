package agent

import (
	"context"
	"crypto/ed25519"
	"path/filepath"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"veltrix/internal/shared"
	"veltrix/internal/trust"
)


func newSignedTestClient(t *testing.T, handler *CommandHandler) (*Client, ed25519.PrivateKey) {
 t.Helper()
 publicKey, privateKey, err := trust.GenerateKeyPair(); if err != nil { t.Fatal(err) }
 guard, err := trust.OpenReplayGuard(filepath.Join(t.TempDir(), "private", "replay.json")); if err != nil { t.Fatal(err) }
 return &Client{cfg:&Config{DeviceID:"test-device"}, handler:handler, commandResults:make(map[string]*commandExecution), commandPublicKey:publicKey, replayGuard:guard}, privateKey
}

func signedTestCommand(t *testing.T, client *Client, privateKey ed25519.PrivateKey, id, action string, payload []byte, sequence uint64) *shared.Command {
 t.Helper()
 now := time.Now().Unix()
 signed, err := trust.SignCommand(trust.SignedCommand{IssuerID:"test-control-plane",TargetID:client.cfg.DeviceID,CommandID:id,Sequence:sequence,IssuedAt:now,ExpiresAt:now+600,Action:action,Payload:payload},privateKey)
 if err != nil { t.Fatal(err) }
 return &shared.Command{Id:id,Action:action,Payload:payload,SignatureVersion:signed.Version,SigningKeyID:signed.KeyID,IssuerID:signed.IssuerID,TargetID:signed.TargetID,Sequence:signed.Sequence,IssuedAt:signed.IssuedAt,ExpiresAt:signed.ExpiresAt,Signature:signed.Signature}
}

func testWebSocketPair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		accepted <- conn
	}))
	t.Cleanup(server.Close)

	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial test websocket: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	select {
	case serverConn := <-accepted:
		t.Cleanup(func() { _ = serverConn.Close() })
		return client, serverConn
	case <-time.After(2 * time.Second):
		t.Fatal("server did not accept websocket")
		return nil, nil
	}
}

func TestOldSessionReaderCannotCloseReplacementSocket(t *testing.T) {
	oldClient, oldServer := testWebSocketPair(t)
	newClient, newServer := testWebSocketPair(t)

	client := &Client{}
	client.ws = newClient

	readerDone := make(chan struct{})
	go func() {
		client.readPump(context.Background(), oldClient)
		close(readerDone)
	}()

	// Install the replacement before the old reader's deferred cleanup runs.
	_ = oldServer.Close()
	select {
	case <-readerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("old session reader did not stop")
	}

	if err := client.SendEvent("session_scope_test", map[string]string{"ok": "true"}); err != nil {
		t.Fatalf("replacement websocket was closed by old reader: %v", err)
	}
	_ = newServer.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, message, err := newServer.ReadMessage()
	if err != nil {
		t.Fatalf("read from replacement websocket: %v", err)
	}
	if len(message) == 0 {
		t.Fatal("replacement websocket received an empty message")
	}
}

func TestWaitReconnectStopsImmediatelyWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	started := time.Now()
	if waitReconnect(ctx) {
		t.Fatal("reconnect wait continued after context cancellation")
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("reconnect cancellation took too long: %s", elapsed)
	}
}


func TestCommandDeduplicationTracksOneWaiterPerReplacementSession(t *testing.T) {
	client := &Client{commandResults: make(map[string]*commandExecution)}
	origin := &websocket.Conn{}
	replacement := &websocket.Conn{}

	first, execute, cached := client.beginCommand("same-command", origin)
	if !execute || cached != nil {
		t.Fatalf("first delivery should own execution: execute=%v cached=%#v", execute, cached)
	}

	// Retries on the original socket must not create redundant result writes.
	if _, execute, cached = client.beginCommand("same-command", origin); execute || cached != nil {
		t.Fatalf("same-session duplicate should wait for original result")
	}
	if len(first.waiters) != 0 {
		t.Fatalf("origin socket unexpectedly registered as a waiter: %d", len(first.waiters))
	}

	// Repeated deliveries on one replacement socket are coalesced.
	client.beginCommand("same-command", replacement)
	client.beginCommand("same-command", replacement)
	if len(first.waiters) != 1 {
		t.Fatalf("expected one waiter for replacement session, got %d", len(first.waiters))
	}

	result := &shared.Result{Id: "same-command", Ok: true, Message: "completed"}
	waiters := client.completeCommand(first, result)
	if len(waiters) != 1 {
		t.Fatalf("expected one replacement-session replay, got %d", len(waiters))
	}
	if _, ok := waiters[replacement]; !ok {
		t.Fatal("replacement session was not retained for result replay")
	}

	_, execute, cached = client.beginCommand("same-command", replacement)
	if execute || cached != result {
		t.Fatalf("completed duplicate should receive cached result: execute=%v cached=%#v", execute, cached)
	}
}


func TestEndedSessionIsRemovedFromInFlightCommandWaiters(t *testing.T) {
	client := &Client{commandResults: make(map[string]*commandExecution)}
	origin := &websocket.Conn{}
	ended := &websocket.Conn{}
	active := &websocket.Conn{}

	execution, shouldExecute, _ := client.beginCommand("long-running", origin)
	if !shouldExecute { t.Fatal("initial command did not start") }
	client.beginCommand("long-running", ended)
	client.beginCommand("long-running", active)

	client.forgetSession(ended)
	if _, ok := execution.waiters[ended]; ok {
		t.Fatal("ended WebSocket remains retained as a result waiter")
	}
	if _, ok := execution.waiters[active]; !ok {
		t.Fatal("active replacement WebSocket was removed")
	}

	result := &shared.Result{Id:"long-running",Ok:true}
	waiters := client.completeCommand(execution, result)
	if len(waiters) != 1 {
		t.Fatalf("expected only active session to receive replay, got %d",len(waiters))
	}
	if _, ok := waiters[active]; !ok {
		t.Fatal("active session did not receive result replay")
	}
}


func TestHandleCommandRegistersExecutionBeforeWritingAck(t *testing.T) {
	clientWS, serverWS := testWebSocketPair(t)
	client, privateKey := newSignedTestClient(t, NewCommandHandler(&Config{DataRoot:t.TempDir()}))

	// Hold the write lock so handleCommand cannot emit ACK yet. The command
	// must already be present in the deduplication table while ACK is blocked.
	client.writeMu.Lock()
	command := signedTestCommand(t, client, privateKey, "register-before-ack", "unknown_test_action", nil, 1)
	done := make(chan struct{})
	go func() {
		client.handleCommand(context.Background(), clientWS, command)
		close(done)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		client.commandMu.Lock()
		_, registered := client.commandResults[command.Id]
		client.commandMu.Unlock()
		if registered {
			break
		}
		if time.Now().After(deadline) {
			client.writeMu.Unlock()
			t.Fatal("command was not registered before ACK could be written")
		}
		time.Sleep(5 * time.Millisecond)
	}
	client.writeMu.Unlock()

	_ = serverWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, message, err := serverWS.ReadMessage()
	if err != nil {
		t.Fatalf("read command ACK: %v", err)
	}
	var envelope shared.Envelope
	if err := shared.Unmarshal(message, &envelope); err != nil {
		t.Fatalf("decode command ACK: %v", err)
	}
	if envelope.Ack == nil || envelope.Ack.Id != command.Id {
		t.Fatalf("unexpected first Agent response: %#v", envelope)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("command handler did not finish")
	}
}


func TestCommandHandlerPanicReturnsResultWithoutCrashingSession(t *testing.T) {
	clientWS, serverWS := testWebSocketPair(t)
	client, privateKey := newSignedTestClient(t, &CommandHandler{})
	command := signedTestCommand(t, client, privateKey, "panic-command", "start_site", []byte("{}"), 1)

	done := make(chan struct{})
	go func() {
		client.handleCommand(context.Background(), clientWS, command)
		close(done)
	}()

	_ = serverWS.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, message, err := serverWS.ReadMessage()
	if err != nil {
		t.Fatalf("read command ACK: %v", err)
	}
	var ack shared.Envelope
	if err := shared.Unmarshal(message, &ack); err != nil {
		t.Fatalf("decode command ACK: %v", err)
	}
	if ack.Ack == nil || ack.Ack.Id != command.Id {
		t.Fatalf("unexpected first Agent response: %#v", ack)
	}

	_, message, err = serverWS.ReadMessage()
	if err != nil {
		t.Fatalf("read command result after handler panic: %v", err)
	}
	var resultEnvelope shared.Envelope
	if err := shared.Unmarshal(message, &resultEnvelope); err != nil {
		t.Fatalf("decode command result: %v", err)
	}
	if resultEnvelope.Result == nil || resultEnvelope.Result.Id != command.Id {
		t.Fatalf("unexpected command result: %#v", resultEnvelope)
	}
	if resultEnvelope.Result.Ok || resultEnvelope.Result.ErrorCode != "agent_command_panic" {
		t.Fatalf("panic was not converted to a command error: %#v", resultEnvelope.Result)
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("command handler did not return after panic")
	}

	// A later command must still be processed over the same WebSocket session.
	client.handler = NewCommandHandler(&Config{DataRoot: t.TempDir()})
	nextCommand := signedTestCommand(t, client, privateKey, "after-panic", "unknown_test_action", nil, 2)
	nextDone := make(chan struct{})
	go func() {
		client.handleCommand(context.Background(), clientWS, nextCommand)
		close(nextDone)
	}()
	// Command execution may emit system-log Events before its ACK or Result.
	// Ignore unrelated events and wait for the two messages belonging to this ID.
	gotAck, gotResult := false, false
	deadline := time.Now().Add(2 * time.Second)
	for !gotAck || !gotResult {
		if err := serverWS.SetReadDeadline(deadline); err != nil {
			t.Fatalf("set follow-up read deadline: %v", err)
		}
		_, message, err = serverWS.ReadMessage()
		if err != nil {
			t.Fatalf("read follow-up command response: %v", err)
		}
		var response shared.Envelope
		if err := shared.Unmarshal(message, &response); err != nil {
			t.Fatalf("decode follow-up command response: %v", err)
		}
		if response.Ack != nil && response.Ack.Id == nextCommand.Id {
			gotAck = true
		}
		if response.Result != nil && response.Result.Id == nextCommand.Id {
			gotResult = true
		}
	}
	if !gotAck || !gotResult {
		t.Fatalf("follow-up command did not receive ACK and RESULT: ack=%v result=%v", gotAck, gotResult)
	}
	select {
	case <-nextDone:
	case <-time.After(2 * time.Second):
		t.Fatal("follow-up command did not finish on the same session")
	}
}
