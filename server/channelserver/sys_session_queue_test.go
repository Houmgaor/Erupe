package channelserver

import (
	"encoding/binary"
	"testing"
	"time"

	"erupe-ce/network"
)

// castedBinary builds the wire form of a MsgSysCastedBinary as QueueSend sees
// it: opcode, char ID, broadcast type, message type, size, payload.
func castedBinary(messageType uint8, payload []byte) []byte {
	bf := make([]byte, 0, 10+len(payload))
	bf = binary.BigEndian.AppendUint16(bf, uint16(network.MSG_SYS_CASTED_BINARY))
	bf = binary.BigEndian.AppendUint32(bf, 0) // charID
	bf = append(bf, BroadcastTypeStage)
	bf = append(bf, messageType)
	bf = binary.BigEndian.AppendUint16(bf, uint16(len(payload)))
	return append(bf, payload...)
}

func TestIsCriticalPacket(t *testing.T) {
	ack := binary.BigEndian.AppendUint16(nil, uint16(network.MSG_SYS_ACK))
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"ack", ack, true},
		{"chat", castedBinary(BinaryMessageTypeChat, []byte("hello")), true},
		{"mail notify", castedBinary(BinaryMessageTypeMailNotify, []byte{1}), true},
		{"state relay", castedBinary(BinaryMessageTypeState, make([]byte, 100)), false},
		{"position relay", castedBinary(BinaryMessageTypeEmote, make([]byte, 4)), false},
		{"stage object", []byte{0x00, 0x19, 0x01, 0x02}, false},
		{"truncated: header cut before type", castedBinary(BinaryMessageTypeChat, nil)[:7], false},
		{"empty", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCriticalPacket(tc.data); got != tc.want {
				t.Errorf("isCriticalPacket(%s) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

// TestQueueSendDoesNotBlockOnFullQueue reproduces the 2026-12-06 disconnect: a
// handler fanning out a crowd walk-in filled a session's queue, then blocked.
// Every QueueSend after that must return promptly; only relayable packets may
// be dropped, critical ones must still be delivered.
func TestQueueSendDoesNotBlockOnFullQueue(t *testing.T) {
	mock := &MockCryptConn{}
	s := createTestSession(mock)
	s.sendPackets = make(chan packet, 4)

	relay := castedBinary(BinaryMessageTypeState, make([]byte, 32))
	for range 4 {
		s.QueueSend(relay)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			s.QueueSend(relay)
		}
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("QueueSend blocked on a full queue; a single slow session can stall the handlers")
	}
	if len(s.sendPackets) != 4 {
		t.Errorf("relayable packets should be dropped when the queue is full, queue = %d", len(s.sendPackets))
	}

	// An ACK must always get through, even with the queue full.
	ackDone := make(chan struct{})
	go func() {
		defer close(ackDone)
		s.QueueAck(1, nil)
	}()
	time.Sleep(10 * time.Millisecond)
	if len(s.sendPackets) != 4 {
		t.Errorf("ACK was enqueued without waiting? queue = %d", len(s.sendPackets))
	}
	select {
	case <-s.sendPackets: // make room; the waiting ACK should take it
	default:
		t.Fatal("queue unexpectedly empty")
	}
	select {
	case <-ackDone:
	case <-time.After(2 * time.Second):
		t.Fatal("critical packet never enqueued after room was made")
	}
	// The ACK went to the back of the queue, behind the relays still in it.
	var last uint16
	for len(s.sendPackets) > 0 {
		last = binary.BigEndian.Uint16((<-s.sendPackets).data)
	}
	if last != uint16(network.MSG_SYS_ACK) {
		t.Errorf("last queue entry opcode = 0x%04X, want MSG_SYS_ACK", last)
	}
}

// TestQueueSendEndsStalledSession: a critical packet that cannot fit within
// sendQueueWait means the client stopped reading. The session must end so the
// player gets a clean relog rather than a silent stall.
func TestQueueSendEndsStalledSession(t *testing.T) {
	saved := sendQueueWait
	sendQueueWait = 20 * time.Millisecond
	t.Cleanup(func() { sendQueueWait = saved })

	s := createTestSession(&MockCryptConn{})
	s.done = make(chan struct{})
	s.sendPackets = make(chan packet, 1)
	s.QueueSend(castedBinary(BinaryMessageTypeState, nil))

	start := time.Now()
	s.QueueAck(1, nil) // queue full, never drained
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("QueueAck took %s, expected to give up after %s", elapsed, sendQueueWait)
	}
	if !s.closed.Load() {
		t.Fatal("session not marked closed after a critical packet could not be delivered")
	}
	select {
	case <-s.done:
	default:
		t.Fatal("done not closed after the stalled session was ended")
	}
}

// TestQueueSendReturnsWhenSessionCloses ensures a handler blocked waiting for
// room does not leak once the session ends.
func TestQueueSendReturnsWhenSessionCloses(t *testing.T) {
	s := createTestSession(&MockCryptConn{})
	s.done = make(chan struct{})
	s.sendPackets = make(chan packet, 1)
	s.QueueSend(castedBinary(BinaryMessageTypeChat, []byte("blocked")))

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.QueueSend(castedBinary(BinaryMessageTypeChat, []byte("waiting")))
	}()
	time.Sleep(20 * time.Millisecond)
	s.ensureDone() // the other half of markClosed; the closed flag is irrelevant here
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("QueueSend did not return after the session was closed")
	}
}

// TestSendLoopEndsSessionOnWriteError pins the second half of the fix: once a
// write fails the session is marked closed instead of retrying forever.
func TestSendLoopEndsSessionOnWriteError(t *testing.T) {
	s := createTestSession(&failingConn{})
	s.sendPackets = make(chan packet, 4)
	s.sendPackets <- packet{castedBinary(BinaryMessageTypeState, nil), true}

	exited := make(chan struct{})
	go func() {
		s.sendLoop()
		close(exited)
	}()
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("sendLoop kept running after a write error")
	}
	if !s.closed.Load() {
		t.Error("session not marked closed after a failed send")
	}
}

type failingConn struct{}

func (f *failingConn) SendPacket([]byte) error     { return errTestWrite }
func (f *failingConn) ReadPacket() ([]byte, error) { return nil, errTestWrite }

var errTestWrite = &writeError{}

type writeError struct{}

func (e *writeError) Error() string { return "use of closed network connection" }
