package channelserver

import (
	"bytes"
	"testing"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/channelserver/compression/nullcomp"
)

// covCTowerRepoErr makes the tower write paths fail.
type covCTowerRepoErr struct{ *mockTowerRepo }

func (m *covCTowerRepoErr) UpdateSkills(_ uint32, _ string, _ int32) error  { return errNotFound }
func (m *covCTowerRepoErr) UpdateProgress(_ uint32, _, _, _, _ int32) error { return errNotFound }
func (m *covCTowerRepoErr) UpdateGems(_ uint32, _ string) error             { return errNotFound }

// covCEarth decodes a doAckEarthSucceed payload: header then entry count.
func covCEarth(t *testing.T, s *Session) (uint32, *byteframe.ByteFrame) {
	t.Helper()
	ack := readAck(t, s)
	bf := byteframe.NewByteFrameFromBytes(ack.Payload)
	bf.ReadUint32()
	bf.ReadUint32()
	bf.ReadUint32()
	return bf.ReadUint32(), bf
}

func covCTowerServer(repo TowerRepo) *Server {
	server := createMockServer()
	server.towerRepo = repo
	ensureTowerService(server)
	return server
}

func TestCovC_GetTowerInfo_SkipsOutOfRangeSkills(t *testing.T) {
	server := covCTowerServer(&mockTowerRepo{towerData: TowerData{TSP: 3, Skills: "5,70000,-70000,7"}})
	s := createMockSession(1, server)
	handleMsgMhfGetTowerInfo(s, &mhfpacket.MsgMhfGetTowerInfo{AckHandle: 1, InfoType: 2})
	n, bf := covCEarth(t, s)
	if n != 1 {
		t.Fatalf("entries = %d", n)
	}
	if tsp := bf.ReadInt32(); tsp != 3 {
		t.Errorf("tsp = %d", tsp)
	}
	got := []int16{bf.ReadInt16(), bf.ReadInt16(), bf.ReadInt16(), bf.ReadInt16()}
	want := []int16{5, 0, 0, 7}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("skill[%d] = %d, want %d", i, got[i], want[i])
		}
	}
}

func TestCovC_PostTowerInfo_ErrorsStillAck(t *testing.T) {
	server := covCTowerServer(&covCTowerRepoErr{&mockTowerRepo{}})
	server.erupeConfig.DebugOptions.QuestTools = true
	s := createMockSession(1, server)
	for i, typ := range []uint32{2, 1} {
		handleMsgMhfPostTowerInfo(s, &mhfpacket.MsgMhfPostTowerInfo{AckHandle: uint32(i + 1), InfoType: typ})
		if ack := readAck(t, s); ack.ErrorCode != 0 || ack.AckHandle != uint32(i+1) {
			t.Errorf("type %d ack = %+v", typ, ack)
		}
	}
}

func TestCovC_GetTenrouirai_Missions(t *testing.T) {
	server := covCTowerServer(&mockTowerRepo{})
	s := createMockSession(1, server)
	handleMsgMhfGetTenrouirai(s, &mhfpacket.MsgMhfGetTenrouirai{AckHandle: 1, DataType: 1})
	n, bf := covCEarth(t, s)
	if int(n) != len(tenrouiraiData) {
		t.Fatalf("entries = %d, want %d", n, len(tenrouiraiData))
	}
	first := tenrouiraiData[0]
	if b := bf.ReadUint8(); b != first.Block {
		t.Errorf("block = %d", b)
	}
	if m := bf.ReadUint8(); m != first.Mission {
		t.Errorf("mission = %d", m)
	}
	if g := bf.ReadUint16(); g != first.Goal {
		t.Errorf("goal = %d", g)
	}
}

func TestCovC_GetTenrouirai_ProgressError(t *testing.T) {
	server := covCTowerServer(&mockTowerRepo{progressErr: errNotFound})
	s := createMockSession(1, server)
	handleMsgMhfGetTenrouirai(s, &mhfpacket.MsgMhfGetTenrouirai{AckHandle: 1, DataType: 4, GuildID: 2})
	n, bf := covCEarth(t, s)
	// Defaults survive the failed read: page 1, all missions 0.
	if n != 1 || bf.ReadUint8() != 1 || bf.ReadUint16() != 0 {
		t.Errorf("unexpected default progress")
	}
}

func TestCovC_GetTenrouirai_ScoresAndRP(t *testing.T) {
	server := covCTowerServer(&mockTowerRepo{
		scores:  []TenrouiraiCharScore{{Score: 42, Name: "Alpha"}, {Score: 7, Name: "Beta"}},
		guildRP: 999,
	})
	s := createMockSession(1, server)
	handleMsgMhfGetTenrouirai(s, &mhfpacket.MsgMhfGetTenrouirai{AckHandle: 1, DataType: 5, GuildID: 3})
	n, bf := covCEarth(t, s)
	if n != 2 || bf.ReadInt32() != 42 {
		t.Errorf("scores: n=%d", n)
	}
	if name := bf.ReadBytes(14); !bytes.HasPrefix(name, []byte("Alpha")) {
		t.Errorf("name = %q", name)
	}

	handleMsgMhfGetTenrouirai(s, &mhfpacket.MsgMhfGetTenrouirai{AckHandle: 2, DataType: 6, GuildID: 3})
	n, bf = covCEarth(t, s)
	bf.ReadUint8()
	if rp := bf.ReadUint32(); n != 1 || rp != 999 {
		t.Errorf("rp = %d n=%d", rp, n)
	}

	// Scores read failure yields an empty list.
	server.towerRepo = &mockTowerRepo{scoresErr: errNotFound}
	handleMsgMhfGetTenrouirai(s, &mhfpacket.MsgMhfGetTenrouirai{AckHandle: 3, DataType: 5})
	if n, _ = covCEarth(t, s); n != 0 {
		t.Errorf("entries on error = %d", n)
	}
}

func covCTowerSaveChar() *mockCharacterRepo {
	charRepo := newMockCharacterRepo()
	data := make([]byte, 150000)
	comp, _ := nullcomp.Compress(data)
	charRepo.loadSaveDataID = 1
	charRepo.loadSaveDataData = comp
	charRepo.loadSaveDataName = "TestPlayer"
	return charRepo
}

func TestCovC_PostTenrouirai_Donate(t *testing.T) {
	cases := []struct {
		name    string
		repo    *mockTowerRepo
		char    *mockCharacterRepo
		want    uint32
		donated uint16
	}{
		// Page 1 requirement is 50 RP; 10 is below it, so all 10 are donated.
		{"partial donation", &mockTowerRepo{page: 1}, covCTowerSaveChar(), 10, 10},
		// Page 0 requirement is 0: the page advances and nothing is consumed.
		{"page advance", &mockTowerRepo{page: 0}, covCTowerSaveChar(), 0, 0},
		{"donation error", &mockTowerRepo{page: 1, pageRPErr: errNotFound}, covCTowerSaveChar(), 0, 0},
		{"no savedata", &mockTowerRepo{page: 1}, func() *mockCharacterRepo {
			r := newMockCharacterRepo()
			r.loadSaveDataErr = errNotFound
			return r
		}(), 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := covCTowerServer(tc.repo)
			server.erupeConfig.RealClientMode = cfg.ZZ
			server.erupeConfig.DebugOptions.QuestTools = true
			server.charRepo = tc.char
			s := createMockSession(1, server)
			handleMsgMhfPostTenrouirai(s, &mhfpacket.MsgMhfPostTenrouirai{AckHandle: 1, Op: 2, GuildID: 4, DonatedRP: 10})
			ack := readAck(t, s)
			if got := byteframe.NewByteFrameFromBytes(ack.Payload).ReadUint32(); got != tc.want {
				t.Errorf("donated = %d, want %d", got, tc.want)
			}
			if tc.repo.donatedRP != tc.donated {
				t.Errorf("repo donatedRP = %d, want %d", tc.repo.donatedRP, tc.donated)
			}
		})
	}
}

func TestCovC_GemInfo(t *testing.T) {
	server := covCTowerServer(&mockTowerRepo{gems: "3,-1,70000,4"})
	server.erupeConfig.DebugOptions.QuestTools = true
	s := createMockSession(1, server)
	handleMsgMhfGetGemInfo(s, &mhfpacket.MsgMhfGetGemInfo{AckHandle: 1, QueryType: 1})
	n, bf := covCEarth(t, s)
	if n != 2 {
		t.Fatalf("gems = %d, want 2 (out of range values skipped)", n)
	}
	if g, q := bf.ReadUint16(), bf.ReadUint16(); g != 1 || q != 3 {
		t.Errorf("gem0 = %d x%d", g, q)
	}
	if g, q := bf.ReadUint16(), bf.ReadUint16(); g != 4 || q != 4 {
		t.Errorf("gem3 = %d x%d", g, q)
	}

	handleMsgMhfGetGemInfo(s, &mhfpacket.MsgMhfGetGemInfo{AckHandle: 2, QueryType: 2})
	if n, _ = covCEarth(t, s); n != 0 {
		t.Errorf("history = %d", n)
	}

	server.towerRepo = &covCTowerRepoErr{&mockTowerRepo{}}
	ensureTowerService(server)
	handleMsgMhfPostGemInfo(s, &mhfpacket.MsgMhfPostGemInfo{AckHandle: 3, Op: 1, Gem: 0x0101, Quantity: 1})
	if ack := readAck(t, s); ack.ErrorCode != 0 || ack.AckHandle != 3 {
		t.Errorf("ack = %+v", ack)
	}
}
