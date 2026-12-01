package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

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
