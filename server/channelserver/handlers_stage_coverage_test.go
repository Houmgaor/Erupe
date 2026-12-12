package channelserver

import (
	"bytes"
	"testing"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/stringstack"
	"erupe-ce/network"
	"erupe-ce/network/mhfpacket"
)

// covCPackets drains every queued packet and returns the raw frames.
func covCPackets(s *Session) [][]byte {
	var out [][]byte
	for {
		select {
		case p := <-s.sendPackets:
			out = append(out, p.data)
		default:
			return out
		}
	}
}

func covCOpcode(frame []byte) uint16 {
	return byteframe.NewByteFrameFromBytes(frame).ReadUint16()
}

func covCStageSession(charID uint32, server *Server) *Session {
	s := createMockSession(charID, server)
	s.stageMoveStack = stringstack.New()
	return s
}

func TestCovC_WaitStageBinary(t *testing.T) {
	server := createMockServer()
	s := covCStageSession(1, server)
	stage := NewStage("sl1Qs1")
	stage.rawBinaryData[stageBinaryKey{2, 3}] = []byte{9, 8, 7}
	server.stages.Store(stage.id, stage)

	cases := []struct {
		name   string
		stage  string
		t0, t1 uint8
		want   []byte
	}{
		{"missing stage", "nope", 0, 0, []byte{0, 0, 0, 0}},
		{"player count shortcut", stage.id, 1, 12, []byte{4, 0, 0, 0, 0, 0, 0, 0}},
		{"binary present", stage.id, 2, 3, []byte{9, 8, 7}},
	}
	for i, tc := range cases {
		handleMsgSysWaitStageBinary(s, &mhfpacket.MsgSysWaitStageBinary{AckHandle: uint32(i), StageID: tc.stage, BinaryType0: tc.t0, BinaryType1: tc.t1})
		if ack := readAck(t, s); !bytes.Equal(ack.Payload, tc.want) {
			t.Errorf("%s: payload = %x, want %x", tc.name, ack.Payload, tc.want)
		}
	}
}

func TestCovC_EnumerateStage_Filtering(t *testing.T) {
	server := createMockServer()
	s := covCStageSession(1, server)
	other := covCStageSession(2, server)

	lobby := NewStage("sl2Ls210_room")
	lobby.clients[other] = 2
	lobby.reservedClientSlots[3] = true
	lobby.locked = true
	lobby.password = "pw"
	lobby.maxPlayers = 4
	server.stages.Store(lobby.id, lobby)

	quest := NewStage("sl1Qs5_room")
	quest.clients[other] = 2
	quest.reservedClientSlots[3] = true
	server.stages.Store(quest.id, quest)

	server.stages.Store("sl2Ls210_empty", NewStage("sl2Ls210_empty"))

	check := func(prefix string, wantThird uint16, wantFlags uint8, wantID string) {
		t.Helper()
		handleMsgSysEnumerateStage(s, &mhfpacket.MsgSysEnumerateStage{AckHandle: 1, StagePrefix: prefix})
		bf := byteframe.NewByteFrameFromBytes(readAck(t, s).Payload)
		if n := bf.ReadUint16(); n != 1 {
			t.Fatalf("%s: joinable = %d, want 1", prefix, n)
		}
		if r, c := bf.ReadUint16(), bf.ReadUint16(); r != 1 || c != 1 {
			t.Errorf("%s: reserved=%d clients=%d", prefix, r, c)
		}
		if third := bf.ReadUint16(); third != wantThird {
			t.Errorf("%s: displayed count = %d, want %d", prefix, third, wantThird)
		}
		bf.ReadUint16()
		if f := bf.ReadUint8(); f != wantFlags {
			t.Errorf("%s: flags = %d, want %d", prefix, f, wantFlags)
		}
		l := bf.ReadUint8()
		if id := string(bytes.TrimRight(bf.ReadBytes(uint(l)), "\x00")); id != wantID {
			t.Errorf("%s: id = %q", prefix, id)
		}
	}
	// Lobbies count reservations too; locked and password-protected.
	check("sl2Ls210", 2, 3, lobby.id)
	check("Qs5", 1, 0, quest.id)
}

func TestCovC_DoStageTransfer_NotifiesExistingState(t *testing.T) {
	server := createMockServer()
	s := covCStageSession(1, server)
	loaded := covCStageSession(2, server)
	loaded.loaded = true
	notLoaded := covCStageSession(3, server)
	server.sessions[&mockConn{}] = s
	server.sessions[&mockConn{}] = loaded
	server.sessions[&mockConn{}] = notLoaded

	// The old stage holds an object owned by s, which must be removed.
	old := NewStage("sl1Qs_old")
	old.clients[s] = 1
	old.clients[loaded] = 2
	old.objects[1] = &Object{id: 100, ownerCharID: 1}
	server.stages.Store(old.id, old)
	s.stage = old
	loaded.stage = old

	target := NewStage("sl1Ns_target")
	target.objects[2] = &Object{id: 200, ownerCharID: 2, x: 1}
	target.objects[1] = &Object{id: 101, ownerCharID: 1}
	server.stages.Store(target.id, target)

	doStageTransfer(s, 55, target.id)

	if s.stage != target || !s.loaded {
		t.Fatal("session not moved/loaded")
	}
	if _, ok := old.objects[1]; ok {
		t.Error("owned object not removed from the old stage")
	}
	if _, ok := old.clients[s]; ok {
		t.Error("session still a client of the old stage")
	}
	// The remaining player in the old stage is told the object is gone.
	if ops := covCPackets(loaded); len(ops) != 1 || covCOpcode(ops[0]) != uint16(network.MSG_SYS_DELETE_OBJECT) {
		t.Errorf("old-stage peer packets = %d", len(ops))
	}

	frames := covCPackets(s)
	if len(frames) != 3 {
		t.Fatalf("got %d frames, want cleanup+ack+notif", len(frames))
	}
	if covCOpcode(frames[0]) != uint16(network.MSG_SYS_CLEANUP_OBJECT) || covCOpcode(frames[1]) != uint16(network.MSG_SYS_ACK) {
		t.Errorf("unexpected order %#x %#x", covCOpcode(frames[0]), covCOpcode(frames[1]))
	}
	notif := frames[2]
	if covCOpcode(notif) != uint16(network.MSG_SYS_INSERT_USER) {
		t.Errorf("notif starts with %#x, want INSERT_USER for the loaded peer", covCOpcode(notif))
	}
	dup := []byte{byte(network.MSG_SYS_DUPLICATE_OBJECT >> 8), byte(network.MSG_SYS_DUPLICATE_OBJECT)}
	if bytes.Count(notif, dup) < 1 {
		t.Error("foreign object not duplicated")
	}
}

func TestCovC_EnterStage_PushesAndClearsReservation(t *testing.T) {
	server := createMockServer()
	s := covCStageSession(1, server)
	from := NewStage("sl1Ns_from")
	from.clients[s] = 1
	server.stages.Store(from.id, from)
	s.stage = from
	s.reservationStage = NewStage("res")

	handleMsgSysEnterStage(s, &mhfpacket.MsgSysEnterStage{AckHandle: 1, StageID: "sl1Ns_to"})
	if s.reservationStage != nil {
		t.Error("reservation not cleared")
	}
	if top, _ := s.stageMoveStack.Pop(); top != from.id {
		t.Errorf("move stack top = %q", top)
	}
	if v, ok := from.reservedClientSlots[1]; !ok || v {
		t.Errorf("old stage slot = %v, %v; want false, true", v, ok)
	}
	if s.stage == nil || s.stage.id != "sl1Ns_to" {
		t.Error("not transferred")
	}
}

func covCFullStage(server *Server, id string) *Stage {
	st := NewStage(id)
	st.maxPlayers = 1
	st.reservedClientSlots[99] = true
	server.stages.Store(id, st)
	return st
}

func TestCovC_StageFullRejections(t *testing.T) {
	server := createMockServer()
	s := covCStageSession(1, server)
	covCFullStage(server, "full")

	handleMsgSysEnterStage(s, &mhfpacket.MsgSysEnterStage{AckHandle: 1, StageID: "full"})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("enter: %+v", ack)
	}
	handleMsgSysMoveStage(s, &mhfpacket.MsgSysMoveStage{AckHandle: 2, StageID: "full"})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("move: %+v", ack)
	}
	s.stageMoveStack.Push("full")
	handleMsgSysBackStage(s, &mhfpacket.MsgSysBackStage{AckHandle: 3})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("back: %+v", ack)
	}
	if top, _ := s.stageMoveStack.Pop(); top != "full" {
		t.Errorf("back stage not re-pushed, top = %q", top)
	}
	if s.stage != nil {
		t.Error("session should not have moved")
	}

	// A reservation in a full stage still lets the player in.
	st, _ := server.stages.Get("full")
	st.reservedClientSlots[1] = true
	if isStageFull(s, "full") {
		t.Error("reserved player must not see the stage as full")
	}
}

func TestCovC_BackStage_ClearsSlots(t *testing.T) {
	server := createMockServer()
	s := covCStageSession(1, server)
	cur := NewStage("sl1Qs_cur")
	cur.reservedClientSlots[1] = true
	cur.clients[s] = 1
	server.stages.Store(cur.id, cur)
	s.stage = cur
	back := NewStage("sl1Ns_back")
	back.reservedClientSlots[1] = true
	server.stages.Store(back.id, back)
	s.stageMoveStack.Push(back.id)

	handleMsgSysBackStage(s, &mhfpacket.MsgSysBackStage{AckHandle: 1})
	if _, ok := cur.reservedClientSlots[1]; ok {
		t.Error("current stage slot not cleared")
	}
	if _, ok := back.reservedClientSlots[1]; ok {
		t.Error("back stage slot not cleared")
	}
	if s.stage != back {
		t.Error("not moved back")
	}
}
