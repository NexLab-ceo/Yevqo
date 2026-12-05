package control

import (
	"context"
	"crypto/ed25519"
	"path/filepath"
	"testing"
	"time"

	"veltrix/internal/shared"
	"veltrix/internal/trust"
)


func newSignedCommandTestConn(t *testing.T) *AgentConn {
 t.Helper()
 _, privateKey, err := trust.GenerateKeyPair(); if err != nil { t.Fatal(err) }
 sequence, err := trust.OpenSequenceCounter(filepath.Join(t.TempDir(), "private", "sequence.json")); if err != nil { t.Fatal(err) }
 return &AgentConn{Device:&shared.Device{ID:1,UserID:1,DeviceID:"test-device"}, signingPrivateKey:ed25519.PrivateKey(privateKey), sequence:sequence,
  send:make(chan []byte,1),pending:make(map[string]*pendingCommand),done:make(chan struct{})}
}

func TestHubReplacesOldDeviceConnection(t *testing.T) {
	hub := NewHub()
	oldConn := &AgentConn{Device:&shared.Device{ID:7}}
	newConn := &AgentConn{Device:&shared.Device{ID:7}}
	hub.Add(oldConn)
	hub.Add(newConn)
	got, ok := hub.Get(7)
	if !ok || got != newConn { t.Fatal("hub did not retain the newest device connection") }
	if hub.RemoveConn(oldConn) { t.Fatal("stale connection removed the active connection") }
	got, ok = hub.Get(7)
	if !ok || got != newConn { t.Fatal("stale connection teardown removed the replacement") }
	if !hub.RemoveConn(newConn) { t.Fatal("active connection could not be removed") }
}

func TestAgentConnShutdownFailsPendingCommands(t *testing.T) {
	resultCh := make(chan *shared.Result, 1)
	conn := &AgentConn{done:make(chan struct{}),pending:map[string]*pendingCommand{"cmd-1":{ack:make(chan struct{}),result:resultCh}}}
	conn.shutdown()
	select {
	case <-conn.done:
	default:
		t.Fatal("shutdown did not close done channel")
	}
	select {
	case result := <-resultCh:
		if result.Ok || result.Message != "Agent disconnected" || result.ErrorCode != "agent_disconnected" { t.Fatalf("unexpected pending result: %#v",result) }
	default:
		t.Fatal("shutdown did not release pending command")
	}
	if len(conn.pending)!=0 { t.Fatalf("pending commands remain: %d",len(conn.pending)) }
}

func TestAgentConnAcknowledgementClosesPendingAck(t *testing.T) {
	ack := make(chan struct{})
	result := make(chan *shared.Result, 1)
	conn := &AgentConn{pending:map[string]*pendingCommand{"cmd-ack":{ack:ack,result:result}}}
	conn.handleAck(&shared.CommandAck{Id:"cmd-ack"})
	select {
	case <-ack:
	default:
		t.Fatal("ACK did not release the delivery wait")
	}
	if len(conn.pending) != 1 {
		t.Fatalf("ACK should not remove pending command before Result; got %d", len(conn.pending))
	}
}

func TestAgentConnResultAlsoConfirmsDelivery(t *testing.T) {
	ack := make(chan struct{})
	result := make(chan *shared.Result, 1)
	conn := &AgentConn{pending:map[string]*pendingCommand{"cmd-result":{ack:ack,result:result}}}
	conn.handleResult(&shared.Result{Id:"cmd-result",Ok:true})
	select {
	case <-ack:
	default:
		t.Fatal("Result did not imply successful delivery")
	}
	select {
	case got := <-result:
		if !got.Ok { t.Fatalf("unexpected result: %#v", got) }
	default:
		t.Fatal("Result was not forwarded to the waiting command")
	}
	if len(conn.pending) != 0 { t.Fatalf("completed command remains pending: %d",len(conn.pending)) }
}

func TestSendCommandReturnsBufferedResultWhenConnectionClosesDuringAckWait(t *testing.T) {
	conn := newSignedCommandTestConn(t)
	resultCh := make(chan *shared.Result, 1)
	errCh := make(chan error, 1)
	go func() {
		result, err := conn.SendCommand(context.Background(), "get_metrics", nil)
		if err != nil {
			errCh <- err
			return
		}
		resultCh <- result
	}()

	var command shared.Envelope
	select {
	case message := <-conn.send:
		if err := shared.Unmarshal(message, &command); err != nil {
			t.Fatalf("decode command: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("command was not queued")
	}
	if command.Command == nil || command.Command.Id == "" {
		t.Fatal("queued message did not contain a command ID")
	}

	// Make the final Result and disconnect visible together while SendCommand
	// is waiting for its delivery ACK.
	conn.handleResult(&shared.Result{Id: command.Command.Id, Ok: true, Message: "completed"})
	conn.shutdown()

	select {
	case result := <-resultCh:
		if result == nil || !result.Ok || result.Message != "completed" {
			t.Fatalf("unexpected command result: %#v", result)
		}
	case err := <-errCh:
		t.Fatalf("buffered command result was lost during disconnect: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("SendCommand did not return")
	}
}


func TestSendCommandReturnsErrorWhenAgentDisconnectsAfterAck(t *testing.T) {
	for attempt := 0; attempt < 64; attempt++ {
		conn := newSignedCommandTestConn(t)
		type outcome struct {
			result *shared.Result
			err error
		}
		outcomeCh := make(chan outcome, 1)
		go func() {
			result, err := conn.SendCommand(context.Background(), "get_metrics", nil)
			outcomeCh <- outcome{result: result, err: err}
		}()

		var command shared.Envelope
		select {
		case message := <-conn.send:
			if err := shared.Unmarshal(message, &command); err != nil {
				t.Fatalf("decode command: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("command was not queued")
		}
		if command.Command == nil || command.Command.Id == "" {
			t.Fatal("queued message did not contain a command ID")
		}

		// ACK confirms delivery, but the Agent disconnects before execution
		// result arrives. The synthetic disconnect sentinel must become an error.
		conn.handleAck(&shared.CommandAck{Id: command.Command.Id})
		conn.shutdown()

		select {
		case got := <-outcomeCh:
			if got.err == nil {
				t.Fatalf("attempt %d: expected disconnect error, got result %#v", attempt, got.result)
			}
			if got.result != nil {
				t.Fatalf("attempt %d: unexpected result on disconnect: %#v", attempt, got.result)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("attempt %d: SendCommand did not return", attempt)
		}
	}
}
