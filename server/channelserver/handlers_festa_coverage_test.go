package channelserver

import (
	"encoding/binary"
	"testing"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// covBFestaRepo extends mockFestaRepo with errors for the write methods
// the base mock stubs out.
type covBFestaRepo struct {
	*mockFestaRepo
	writeErr   error
	voted      uint32
	registered string
	claimed    []uint32
}

func (m *covBFestaRepo) VoteTrial(_ uint32, trialID uint32) error {
	m.voted = trialID
	return m.writeErr
}
func (m *covBFestaRepo) RegisterGuild(_ uint32, team string) error {
	m.registered = team
	return m.writeErr
}
func (m *covBFestaRepo) ClaimPrize(prizeID uint32, _ uint32) error {
	m.claimed = append(m.claimed, prizeID)
	return m.writeErr
}

func TestCovB_InfoFesta_LegacyClientFiltersAndErrors(t *testing.T) {
	server, _ := covBServer(cfg.F5)
	server.erupeConfig.DebugOptions.FestaOverride = 1
	server.erupeConfig.GameplayOptions.MaximumFP = 200000
	server.festaRepo = &mockFestaRepo{
		eventsErr: errCovB,
		teamErr:   errCovB,
		trialsErr: errCovB,
		topErr:    errCovB,
		topWinErr: errCovB,
		trials: []FestaTrial{
			{ID: 1, Objective: 1, GoalID: 50, Monopoly: FestivalColorBlue},   // kept
			{ID: 2, Objective: 2, GoalID: 150, Monopoly: FestivalColorRed},   // monster too new
			{ID: 3, Objective: 4, GoalID: 7000, Monopoly: FestivalColorNone}, // item too new
			{ID: 4, Objective: 4, GoalID: 100, Monopoly: FestivalColorNone},  // kept
		},
	}
	s := createMockSession(1, server)
	handleMsgMhfInfoFesta(s, &mhfpacket.MsgMhfInfoFesta{AckHandle: 1})
	ack := covBReadAck(t, s)
	d := ack.data
	if id := binary.BigEndian.Uint32(d[0:4]); id != 0xDEADBEEF {
		t.Errorf("festa id = %#x, want sentinel", id)
	}
	bf := byteframe.NewByteFrameFromBytes(d[43:])
	if n := bf.ReadUint16(); n != 2 {
		t.Fatalf("trial count = %d, want 2", n)
	}
	if id := bf.ReadUint32(); id != 1 {
		t.Errorf("first trial = %d", id)
	}
	bf.ReadBytes(16)
	if id := bf.ReadUint32(); id != 4 {
		t.Errorf("second trial = %d", id)
	}
	bf.ReadBytes(16)
	if n := bf.ReadUint16(); n != 15 {
		t.Errorf("reward count = %d, want 15 (item 7011 filtered)", n)
	}
	bf.ReadBytes(15 * 8)
	if fp := bf.ReadUint16(); fp != 0xFFFF {
		t.Errorf("max FP = %#x, want clamped 0xFFFF", fp)
	}
	if server.erupeConfig.GameplayOptions.MaximumFP != 0xFFFF {
		t.Errorf("config MaximumFP = %d, want clamped", server.erupeConfig.GameplayOptions.MaximumFP)
	}
}

func TestCovB_InfoFesta_EnsureEventError(t *testing.T) {
	server, _ := covBServer(cfg.ZZ)
	server.erupeConfig.DebugOptions.FestaOverride = -1
	repo := &mockFestaRepo{cleanupErr: errCovB}
	server.festaRepo = repo
	ensureFestaService(server)
	s := createMockSession(1, server)
	handleMsgMhfInfoFesta(s, &mhfpacket.MsgMhfInfoFesta{AckHandle: 1})
	if !repo.cleanupCalled {
		t.Error("expected cleanup attempt")
	}
	// Start falls back to 0, which is in the past: a full response is sent.
	if ack := covBReadAck(t, s); len(ack.data) <= 4 {
		t.Errorf("expected full festa info, got %d bytes", len(ack.data))
	}
}

func TestCovB_StateFestaU(t *testing.T) {
	t.Run("claimed with errors", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.hasAppErr = errCovB
		server.festaRepo = &mockFestaRepo{charErr: errCovB, hasClaimed: true}
		s := createMockSession(1, server)
		handleMsgMhfStateFestaU(s, &mhfpacket.MsgMhfStateFestaU{AckHandle: 1})
		ack := covBReadAck(t, s)
		if len(ack.data) != 6 || ack.data[4] != 0 || ack.data[5] != 1 {
			t.Errorf("data = %x, want claimed flags 00 01", ack.data)
		}
	})
}

func TestCovB_StateFestaG_ApplicantError(t *testing.T) {
	server, repo := covBServer(cfg.ZZ)
	repo.guild = &Guild{ID: 1, Souls: 99}
	repo.hasAppResult = true
	repo.hasAppErr = errCovB
	server.festaRepo = &mockFestaRepo{}
	s := createMockSession(1, server)
	handleMsgMhfStateFestaG(s, &mhfpacket.MsgMhfStateFestaG{AckHandle: 1})
	ack := covBReadAck(t, s)
	if binary.BigEndian.Uint32(ack.data[0:4]) != 0 || int32(binary.BigEndian.Uint32(ack.data[8:12])) != -1 {
		t.Errorf("data = %x, want applicant placeholder", ack.data)
	}
}

func TestCovB_EnumerateFestaMember(t *testing.T) {
	t.Run("members error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.membersErrByID = map[uint32]error{1: errCovB}
		s := createMockSession(1, server)
		handleMsgMhfEnumerateFestaMember(s, &mhfpacket.MsgMhfEnumerateFestaMember{AckHandle: 1})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d", ack.code)
		}
	})
	t.Run("legacy uint16 souls", func(t *testing.T) {
		server, repo := covBServer(cfg.Z1)
		repo.guild = &Guild{ID: 1}
		repo.membersByGuild = map[uint32][]*GuildMember{1: {
			{CharID: 1, Souls: 5}, {CharID: 2, Souls: 0}, {CharID: 3, Souls: 70000},
		}}
		s := createMockSession(1, server)
		handleMsgMhfEnumerateFestaMember(s, &mhfpacket.MsgMhfEnumerateFestaMember{AckHandle: 1})
		bf := byteframe.NewByteFrameFromBytes(covBReadAck(t, s).data)
		if n := bf.ReadUint16(); n != 2 {
			t.Fatalf("count = %d, want 2", n)
		}
		bf.ReadUint16()
		if id := bf.ReadUint32(); id != 3 {
			t.Errorf("top member = %d, want 3", id)
		}
		if souls := bf.ReadUint16(); souls != uint16(70000&0xFFFF) {
			t.Errorf("souls = %d", souls)
		}
		bf.ReadUint16()
		if id := bf.ReadUint32(); id != 1 {
			t.Errorf("second member = %d", id)
		}
	})
}

func TestCovB_FestaWriteErrorsStillAck(t *testing.T) {
	server, repo := covBServer(cfg.ZZ)
	repo.guild = &Guild{ID: 7}
	festa := &covBFestaRepo{mockFestaRepo: &mockFestaRepo{submitErr: errCovB}, writeErr: errCovB}
	server.festaRepo = festa
	ensureFestaService(server)
	s := createMockSession(1, server)

	handleMsgMhfVoteFesta(s, &mhfpacket.MsgMhfVoteFesta{AckHandle: 1, TrialID: 42})
	handleMsgMhfChargeFesta(s, &mhfpacket.MsgMhfChargeFesta{AckHandle: 2, GuildID: 7, Souls: []uint16{0, 3}})
	handleMsgMhfAcquireFesta(s, &mhfpacket.MsgMhfAcquireFesta{AckHandle: 3})
	handleMsgMhfAcquireFestaPersonalPrize(s, &mhfpacket.MsgMhfAcquireFestaPersonalPrize{AckHandle: 4, PrizeID: 5})
	handleMsgMhfAcquireFestaIntermediatePrize(s, &mhfpacket.MsgMhfAcquireFestaIntermediatePrize{AckHandle: 5, PrizeID: 6})
	handleMsgMhfEntryFesta(s, &mhfpacket.MsgMhfEntryFesta{AckHandle: 6})

	for want := uint32(1); want <= 6; want++ {
		ack := covBReadAck(t, s)
		if ack.handle != want || ack.code != 0 {
			t.Errorf("ack %d = %+v", want, ack)
		}
		if want == 6 {
			team := binary.BigEndian.Uint32(ack.data)
			wantTeam := map[uint32]string{0: "blue", 1: "red"}[team]
			if festa.registered != wantTeam {
				t.Errorf("registered %q for team %d", festa.registered, team)
			}
		}
	}
	if festa.voted != 42 {
		t.Errorf("voted = %d", festa.voted)
	}
	if len(festa.submittedSouls) != 2 {
		t.Errorf("submitted souls = %v", festa.submittedSouls)
	}
	if len(festa.claimed) != 3 || festa.claimed[0] != 0 || festa.claimed[1] != 5 || festa.claimed[2] != 6 {
		t.Errorf("claimed = %v", festa.claimed)
	}
}

func TestCovB_EntryFesta_NoGuild(t *testing.T) {
	server, _ := covBServer(cfg.ZZ)
	festa := &covBFestaRepo{mockFestaRepo: &mockFestaRepo{}}
	server.festaRepo = festa
	s := createMockSession(1, server)
	handleMsgMhfEntryFesta(s, &mhfpacket.MsgMhfEntryFesta{AckHandle: 1})
	if ack := covBReadAck(t, s); ack.code != 1 {
		t.Errorf("code = %d, want fail", ack.code)
	}
	if festa.registered != "" {
		t.Error("must not register without a guild")
	}
}

func TestCovB_PrizeList_Error(t *testing.T) {
	server, _ := covBServer(cfg.ZZ)
	server.festaRepo = &mockFestaRepo{prizesErr: errCovB, prizes: []Prize{{ID: 1}}}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateFestaPersonalPrize(s, &mhfpacket.MsgMhfEnumerateFestaPersonalPrize{AckHandle: 1})
	if ack := covBReadAck(t, s); binary.BigEndian.Uint32(ack.data) != 0 || len(ack.data) != 4 {
		t.Errorf("data = %x, want empty list", ack.data)
	}
}
