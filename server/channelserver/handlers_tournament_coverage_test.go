package channelserver

import (
	"errors"
	"testing"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// covAErrTournamentRepo fails the secondary lookups that mockTournamentRepo
// cannot fail, and records SubmitResult calls.
type covAErrTournamentRepo struct {
	mockTournamentRepo
	listErr   error
	submitErr error
	submitted [][5]uint32
}

func (m *covAErrTournamentRepo) GetCups(id uint32) ([]TournamentCup, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return m.mockTournamentRepo.GetCups(id)
}

func (m *covAErrTournamentRepo) GetSubEvents() ([]TournamentSubEvent, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return m.mockTournamentRepo.GetSubEvents()
}

func (m *covAErrTournamentRepo) GetLeaderboard(id uint32) ([]TournamentRankEntry, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return m.mockTournamentRepo.GetLeaderboard(id)
}

func (m *covAErrTournamentRepo) SubmitResult(a, b, c, d, e uint32) error {
	m.submitted = append(m.submitted, [5]uint32{a, b, c, d, e})
	return m.submitErr
}

// covAActiveTournament returns a tournament in its hunting phase (state 2).
func covAActiveTournament() *Tournament {
	now := TimeAdjusted().Unix()
	return &Tournament{
		ID:         42,
		Name:       NewLocalizedPlain("Cup"),
		StartTime:  now - 3600,
		EntryEnd:   now - 60,
		RankingEnd: now + 3600,
		RewardEnd:  now + 7200,
	}
}

func covAReadPascal8(bf *byteframe.ByteFrame) string {
	l := bf.ReadUint8()
	b := bf.ReadBytes(uint(l))
	if l == 0 {
		return ""
	}
	return string(b[:l-1])
}

func TestCovA_EnumerateRanking_ActiveTournament(t *testing.T) {
	tour := covAActiveTournament()
	server := createMockServer()
	server.tournamentRepo = &mockTournamentRepo{
		active: tour,
		subEvents: []TournamentSubEvent{
			{ID: 7, CupGroup: 1, EventSubType: -1, QuestFileID: 60001, Name: NewLocalizedPlain("Rath")},
		},
		cups: []TournamentCup{
			{ID: 3, CupGroup: 1, CupType: 2, Unk: 4, Name: NewLocalizedPlain("Speed"), Description: NewLocalizedPlain("Fast")},
		},
	}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateRanking(s, &mhfpacket.MsgMhfEnumerateRanking{AckHandle: 1})
	ack := covAReadAck(t, s)
	bf := byteframe.NewByteFrameFromBytes(ack.payload)
	if v := bf.ReadUint32(); v != uint32(tour.StartTime) {
		t.Errorf("start = %d", v)
	}
	bf.ReadUint32()
	bf.ReadUint32()
	if v := bf.ReadUint32(); v != uint32(tour.RewardEnd) {
		t.Errorf("reward end = %d", v)
	}
	bf.ReadUint32()
	if st := bf.ReadUint8(); st != 2 {
		t.Errorf("state = %d, want 2", st)
	}
	if n := covAReadPascal8(bf); n != "Cup" {
		t.Errorf("name = %q", n)
	}
	if n := bf.ReadUint16(); n != 1 {
		t.Fatalf("sub events = %d", n)
	}
	if id, grp, sub, q := bf.ReadUint32(), bf.ReadUint16(), bf.ReadInt16(), bf.ReadUint32(); id != 7 || grp != 1 || sub != -1 || q != 60001 {
		t.Errorf("sub event = %d/%d/%d/%d", id, grp, sub, q)
	}
	if n := covAReadPascal8(bf); n != "Rath" {
		t.Errorf("sub event name = %q", n)
	}
	if n := bf.ReadUint8(); n != 1 {
		t.Fatalf("cups = %d", n)
	}
	if id, g, ty, u := bf.ReadUint32(), bf.ReadUint16(), bf.ReadUint16(), bf.ReadUint16(); id != 3 || g != 1 || ty != 2 || u != 4 {
		t.Errorf("cup = %d/%d/%d/%d", id, g, ty, u)
	}
	if n := covAReadPascal8(bf); n != "Speed" {
		t.Errorf("cup name = %q", n)
	}
	dl := bf.ReadUint16()
	if d := string(bf.ReadBytes(uint(dl))); d != "Fast\x00" {
		t.Errorf("cup description = %q", d)
	}
	if bf.Err() != nil || int(bf.Index()) != len(ack.payload) {
		t.Errorf("parse err=%v, consumed %d of %d", bf.Err(), bf.Index(), len(ack.payload))
	}
}

func TestCovA_EnumerateRanking_ErrorsDegradeGracefully(t *testing.T) {
	server := createMockServer()
	repo := &covAErrTournamentRepo{listErr: errors.New("boom")}
	repo.active = covAActiveTournament()
	server.tournamentRepo = repo
	s := createMockSession(1, server)
	handleMsgMhfEnumerateRanking(s, &mhfpacket.MsgMhfEnumerateRanking{AckHandle: 1})
	p := covAReadAck(t, s).payload
	// 20 bytes timestamps/now + state + "Cup\0" pascal (5) + u16 + u8.
	if len(p) != 20+1+5+2+1 {
		t.Fatalf("payload len = %d", len(p))
	}
	if p[len(p)-1] != 0 || p[len(p)-2] != 0 || p[len(p)-3] != 0 {
		t.Error("sub-event/cup counts should be zero on error")
	}

	// GetActive error → empty shape.
	server.tournamentRepo = &mockTournamentRepo{activeErr: errors.New("db")}
	handleMsgMhfEnumerateRanking(s, &mhfpacket.MsgMhfEnumerateRanking{AckHandle: 1})
	if p := covAReadAck(t, s).payload; len(p) != emptyEnumerateRankingPayloadLen {
		t.Errorf("error payload len = %d", len(p))
	}
}

func TestCovA_TournamentState_Phases(t *testing.T) {
	tour := &Tournament{StartTime: 100, EntryEnd: 200, RankingEnd: 300, RewardEnd: 400}
	cases := map[int64]uint8{50: 0, 100: 1, 200: 1, 250: 2, 300: 2, 350: 3}
	for now, want := range cases {
		if got := tournamentState(now, tour); got != want {
			t.Errorf("state(%d) = %d, want %d", now, got, want)
		}
	}
}

func TestCovA_EnumerateOrder(t *testing.T) {
	ranks := []TournamentRankEntry{
		{CharID: 5, Rank: 1, Grade: 3, HR: 999, GR: 500, CharName: "Alpha", GuildName: "Guild"},
		{CharID: 6, Rank: 2, Grade: 0, HR: 10, GR: 0, CharName: "Beta", GuildName: ""},
	}
	for _, mode := range []cfg.Mode{cfg.ZZ, cfg.G9} {
		server := createMockServer()
		server.erupeConfig.RealClientMode = mode
		server.tournamentRepo = &mockTournamentRepo{ranks: ranks}
		s := createMockSession(1, server)
		handleMsgMhfEnumerateOrder(s, &mhfpacket.MsgMhfEnumerateOrder{AckHandle: 1, EventID: 77})
		bf := byteframe.NewByteFrameFromBytes(covAReadAck(t, s).payload)
		if ev := bf.ReadUint32(); ev != 77 {
			t.Errorf("event id = %d", ev)
		}
		bf.ReadUint32()
		if n := bf.ReadUint16(); n != 2 {
			t.Fatalf("count = %d", n)
		}
		bf.ReadUint16()
		for _, want := range ranks {
			cid, rank, grade := bf.ReadUint32(), bf.ReadUint32(), bf.ReadUint16()
			bf.ReadUint16()
			hr := bf.ReadUint16()
			var gr uint16
			if mode >= cfg.G10 {
				gr = bf.ReadUint16()
			}
			bf.ReadUint16()
			cl, gl := bf.ReadUint8(), bf.ReadUint8()
			name := string(bf.ReadBytes(uint(cl))[:cl-1])
			guild := string(bf.ReadBytes(uint(gl))[:gl-1])
			wantGR := want.GR
			if mode < cfg.G10 {
				wantGR = 0
			}
			if cid != want.CharID || rank != want.Rank || grade != want.Grade || hr != want.HR || gr != wantGR || name != want.CharName || guild != want.GuildName {
				t.Errorf("mode %d entry = %d/%d/%d/%d/%d/%q/%q, want %+v", int(mode), cid, rank, grade, hr, gr, name, guild, want)
			}
		}
		if bf.Err() != nil {
			t.Fatal(bf.Err())
		}
	}

	server := createMockServer()
	server.tournamentRepo = &covAErrTournamentRepo{listErr: errors.New("x")}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateOrder(s, &mhfpacket.MsgMhfEnumerateOrder{AckHandle: 1, EventID: 1})
	if p := covAReadAck(t, s).payload; len(p) != 12 {
		t.Errorf("error payload len = %d, want 12", len(p))
	}
}

func TestCovA_InfoTournament(t *testing.T) {
	tour := covAActiveTournament()
	info := func(repo TournamentRepo, q uint8) []byte {
		server := createMockServer()
		server.tournamentRepo = repo
		s := createMockSession(1, server)
		handleMsgMhfInfoTournament(s, &mhfpacket.MsgMhfInfoTournament{AckHandle: 1, QueryType: q})
		ack := covAReadAck(t, s)
		if ack.errorCode != 0 {
			t.Fatalf("type %d err=%d", q, ack.errorCode)
		}
		return ack.payload
	}

	// Type 0 with an active tournament.
	bf := byteframe.NewByteFrameFromBytes(info(&mockTournamentRepo{active: tour}, 0))
	bf.ReadUint32()
	if n := bf.ReadUint32(); n != 1 {
		t.Fatalf("type0 count = %d", n)
	}
	if id := bf.ReadUint32(); id != 42 {
		t.Errorf("type0 id = %d", id)
	}
	bf.ReadBytes(4 + 4 + 2 + 2 + 4)
	if st := bf.ReadUint32(); st != uint32(tour.StartTime) {
		t.Errorf("type0 start = %d", st)
	}
	bf.ReadBytes(5*4 + 2 + 8)
	if n := covAReadPascal8(bf); n != "Cup" {
		t.Errorf("type0 name = %q", n)
	}
	// Type 0 with repo error → count 0.
	if p := info(&mockTournamentRepo{activeErr: errors.New("x")}, 0); len(p) != 8 {
		t.Errorf("type0 error len = %d, want 8", len(p))
	}

	// Type 1: registered.
	bf = byteframe.NewByteFrameFromBytes(info(&mockTournamentRepo{active: tour, entry: &TournamentEntry{ID: 99}}, 1))
	bf.ReadUint32()
	if id, entry := bf.ReadUint32(), bf.ReadUint32(); id != 42 || entry != 99 {
		t.Errorf("type1 registered ids = %d/%d", id, entry)
	}
	bf.ReadUint32()
	if reg := bf.ReadUint8(); reg != 1 {
		t.Errorf("type1 registered flag = %d", reg)
	}
	// Type 1: not registered (with an entry error logged).
	bf = byteframe.NewByteFrameFromBytes(info(&mockTournamentRepo{active: tour, entryErr: errors.New("x")}, 1))
	bf.ReadUint32()
	if id, entry := bf.ReadUint32(), bf.ReadUint32(); id != 42 || entry != 0 {
		t.Errorf("type1 unregistered ids = %d/%d", id, entry)
	}
	bf.ReadUint32()
	if reg := bf.ReadUint8(); reg != 0 {
		t.Errorf("type1 unregistered flag = %d", reg)
	}
	// Type 1: no active tournament (and error).
	p := info(&mockTournamentRepo{activeErr: errors.New("x")}, 1)
	if len(p) != 4+4+4+4+1+4+2 || p[16] != 0 {
		t.Errorf("type1 inactive payload = % x", p)
	}

	// Type 2: empty reward lists.
	if p := info(&mockTournamentRepo{}, 2); len(p) != 12 {
		t.Errorf("type2 len = %d, want 12", len(p))
	}
}

func TestCovA_EntryTournament(t *testing.T) {
	tour := covAActiveTournament()
	cases := []struct {
		name     string
		repo     *mockTournamentRepo
		wantBuf  bool
		wantData []byte
	}{
		{"registered", &mockTournamentRepo{active: tour, registerID: 0x01020304}, true, []byte{1, 2, 3, 4}},
		{"register error", &mockTournamentRepo{active: tour, registerErr: errors.New("x")}, false, []byte{0, 0, 0, 0}},
		{"active error", &mockTournamentRepo{activeErr: errors.New("x")}, false, []byte{0, 0, 0, 0}},
		{"no tournament", &mockTournamentRepo{}, false, []byte{0, 0, 0, 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := createMockServer()
			server.tournamentRepo = tc.repo
			s := createMockSession(1, server)
			handleMsgMhfEntryTournament(s, &mhfpacket.MsgMhfEntryTournament{AckHandle: 1})
			ack := covAReadAck(t, s)
			if ack.errorCode != 0 || ack.isBuffer != tc.wantBuf || string(ack.payload) != string(tc.wantData) {
				t.Errorf("ack = %+v", ack)
			}
		})
	}
}

func TestCovA_EnterTournamentQuest_SubmitsResult(t *testing.T) {
	for _, submitErr := range []error{nil, errors.New("x")} {
		server := createMockServer()
		repo := &covAErrTournamentRepo{submitErr: submitErr}
		server.tournamentRepo = repo
		s := createMockSession(9, server)
		handleMsgMhfEnterTournamentQuest(s, &mhfpacket.MsgMhfEnterTournamentQuest{AckHandle: 1, TournamentID: 2, Unk2: 3, QuestSlot: 4, StageHandle: 5})
		if ack := covAReadAck(t, s); ack.errorCode != 0 {
			t.Errorf("err=%d", ack.errorCode)
		}
		if len(repo.submitted) != 1 || repo.submitted[0] != [5]uint32{9, 2, 3, 4, 5} {
			t.Errorf("submitted = %v", repo.submitted)
		}
	}
}
