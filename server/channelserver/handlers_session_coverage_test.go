package channelserver

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// covCLoginUserRepo controls the language lookup during login.
type covCLoginUserRepo struct {
	*mockUserRepoForItems
	lang    string
	langErr error
}

func (m *covCLoginUserRepo) GetLanguage(_ uint32) (string, error) { return m.lang, m.langErr }

// covCLoginCharRepo can fail the last-login update.
type covCLoginCharRepo struct {
	*mockCharacterRepo
	lastLoginErr error
}

func (m *covCLoginCharRepo) UpdateLastLogin(_ uint32, _ int64) error { return m.lastLoginErr }

func covCLoginServer() (*Server, *mockSessionRepo, *covCLoginUserRepo, *covCLoginCharRepo) {
	server := createMockServer()
	server.userBinary = NewUserBinaryStore()
	sess := &mockSessionRepo{}
	user := &covCLoginUserRepo{mockUserRepoForItems: &mockUserRepoForItems{}}
	char := &covCLoginCharRepo{mockCharacterRepo: newMockCharacterRepo()}
	server.sessionRepo = sess
	server.userRepo = user
	server.charRepo = char
	return server, sess, user, char
}

func TestCovC_Login_InvalidTokenClosesConn(t *testing.T) {
	server, sess, _, _ := covCLoginServer()
	sess.validateErr = errNotFound
	conn := &mockConn{}
	s := createMockSession(0, server)
	s.rawConn = conn
	handleMsgSysLogin(s, &mhfpacket.MsgSysLogin{AckHandle: 1, CharID0: 5, LoginTokenString: "bad"})
	if !conn.WasClosed() {
		t.Error("connection not closed on bad token")
	}
	if s.charID != 0 || len(s.sendPackets) != 0 {
		t.Error("session must not be bound or acked")
	}
}

func TestCovC_Login_LanguagePreference(t *testing.T) {
	server, _, user, _ := covCLoginServer()
	server.erupeConfig.DebugOptions.DisableTokenCheck = true
	user.lang = "fr"
	s := createMockSession(0, server)
	handleMsgSysLogin(s, &mhfpacket.MsgSysLogin{AckHandle: 1, CharID0: 5, LoginTokenString: "t"})
	if s.Lang() != "fr" {
		t.Errorf("lang = %q, want fr", s.Lang())
	}

	user.lang, user.langErr = "", errNotFound
	s2 := createMockSession(0, server)
	handleMsgSysLogin(s2, &mhfpacket.MsgSysLogin{AckHandle: 2, CharID0: 6, LoginTokenString: "t"})
	if s2.charID != 6 || s2.userID != 1 {
		t.Errorf("login did not complete: char=%d user=%d", s2.charID, s2.userID)
	}
}

func TestCovC_Login_FailureAcks(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*mockSessionRepo, *covCLoginCharRepo)
	}{
		{"player count", func(s *mockSessionRepo, _ *covCLoginCharRepo) { s.updateErr = errNotFound }},
		{"bind session", func(s *mockSessionRepo, _ *covCLoginCharRepo) { s.bindErr = errNotFound }},
		{"last login", func(_ *mockSessionRepo, c *covCLoginCharRepo) { c.lastLoginErr = errNotFound }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, sess, _, char := covCLoginServer()
			server.erupeConfig.DebugOptions.DisableTokenCheck = true
			tc.setup(sess, char)
			s := createMockSession(0, server)
			handleMsgSysLogin(s, &mhfpacket.MsgSysLogin{AckHandle: 9, CharID0: 5, LoginTokenString: "t"})
			if ack := readAck(t, s); ack.ErrorCode != 1 || ack.AckHandle != 9 {
				t.Errorf("ack = %+v", ack)
			}
		})
	}
}

// covCLobbyParams encodes lobby search parameters, int16 for Z1+ clients and
// int8 before that.
func covCLobbyParams(wide bool, maxResults uint16, params [][]int16) []byte {
	bf := byteframe.NewByteFrame()
	bf.WriteUint8(uint8(len(params)))
	bf.WriteUint16(maxResults)
	for typ, values := range params {
		bf.WriteUint8(uint8(typ))
		bf.WriteUint8(uint8(len(values)))
		for _, v := range values {
			if wide {
				bf.WriteInt16(v)
			} else {
				bf.WriteInt8(int8(v))
			}
		}
	}
	return bf.Data()
}

func covCLobbyStage(server *Server, id string, wide bool, rank, target int16) {
	st := NewStage(id)
	bin := byteframe.NewByteFrame()
	bin.WriteUint32(0)
	for _, v := range []int16{rank, target, 0, 0, 0, 0, 0} {
		if wide {
			bin.WriteInt16(v)
		} else {
			bin.WriteInt8(int8(v))
		}
	}
	st.rawBinaryData[stageBinaryKey{1, 3}] = bin.Data()
	st.rawBinaryData[stageBinaryKey{1, 0}] = []byte{0xA0}
	st.rawBinaryData[stageBinaryKey{1, 1}] = []byte{0xB0, 0xB1}
	st.maxPlayers = 4
	server.stages.Store(id, st)
}

func TestCovC_TransitMessage_LobbySearchFilters(t *testing.T) {
	for _, mode := range []cfg.Mode{cfg.ZZ, cfg.Z1, cfg.G10} {
		t.Run(fmt.Sprintf("mode%d", mode), func(t *testing.T) {
			wide := mode >= cfg.Z1
			server := setupTransitServer()
			server.erupeConfig.RealClientMode = mode
			covCLobbyStage(server, "sl2Ls210_match", wide, 3, 1)
			covCLobbyStage(server, "sl2Ls210_rank", wide, 9, 1)
			covCLobbyStage(server, "sl2Ls210_target", wide, 0, 2)
			covCLobbyStage(server, "sl2Ls463_other", wide, 0, 1)
			server.Registry = NewLocalChannelRegistry([]*Server{server})
			searcher := setupTransitSession(1, server, "192.168.1.50")

			params := [][]int16{
				{5},             // 0: rank restriction
				{1, 7},          // 1: targets
				{1, 2, 3, 5, 0}, // 2: lobby kinds, last wins (Public Bar)
				{4},             // 3: unknown
				{2},             // 4: party size
				{11},            // 5: quest IDs
			}
			handleMsgMhfTransitMessage(searcher, &mhfpacket.MsgMhfTransitMessage{
				AckHandle: 1, SearchType: 4, MessageData: covCLobbyParams(wide, 10, params),
			})
			ack := readAck(t, searcher)
			if n := binary.BigEndian.Uint16(ack.Payload); n != 1 {
				t.Fatalf("results = %d, want 1", n)
			}
			if !bytes.Contains(ack.Payload, []byte("sl2Ls210_match\x00\xA0\xB0\xB1")) {
				t.Errorf("payload lacks matching stage: %x", ack.Payload)
			}
			if ip := binary.BigEndian.Uint32(ack.Payload[2:6]); ip == localhostAddrLE {
				t.Error("non-local searcher must get the real IP")
			}
		})
	}
}

func TestCovC_TransitMessage_LobbySearchLocalhost(t *testing.T) {
	server := setupTransitServer()
	server.erupeConfig.RealClientMode = cfg.ZZ
	covCLobbyStage(server, "sl2Ls210_a", true, 0, 0)
	server.Registry = NewLocalChannelRegistry([]*Server{server})
	searcher := setupTransitSession(1, server, "127.0.0.1")
	handleMsgMhfTransitMessage(searcher, &mhfpacket.MsgMhfTransitMessage{
		AckHandle: 1, SearchType: 4, MessageData: covCLobbyParams(true, 10, nil),
	})
	ack := readAck(t, searcher)
	if binary.BigEndian.Uint16(ack.Payload) != 1 || binary.BigEndian.Uint32(ack.Payload[2:6]) != localhostAddrLE {
		t.Errorf("payload = %x", ack.Payload[:6])
	}
}

func TestCovC_TransitMessage_UserSearchOldClientPadding(t *testing.T) {
	sizeFor := func(mode cfg.Mode) int {
		server := setupTransitServer()
		server.erupeConfig.RealClientMode = mode
		target := setupTransitSession(42, server, "192.168.1.50")
		target.Name = "Pad"
		searcher := setupTransitSession(1, server, "192.168.1.50")
		handleMsgMhfTransitMessage(searcher, &mhfpacket.MsgMhfTransitMessage{
			AckHandle: 1, SearchType: 1, MessageData: buildTransitSearchByCharID(42),
		})
		ack := readAck(t, searcher)
		if binary.BigEndian.Uint16(ack.Payload) != 1 {
			t.Fatalf("mode %v: no result", mode)
		}
		return len(ack.Payload)
	}
	// G1 and older use an 8-byte padding block instead of 40.
	if diff := sizeFor(cfg.ZZ) - sizeFor(cfg.G1); diff != 32 {
		t.Errorf("ZZ vs G1 size difference = %d, want 32", diff)
	}
}
