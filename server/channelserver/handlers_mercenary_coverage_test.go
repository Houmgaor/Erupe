package channelserver

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/channelserver/compression/nullcomp"
)

// covCCharRepoMerc wraps the shared character mock to record mercenary saves
// and inject errors that the base mock cannot produce.
type covCCharRepoMerc struct {
	*mockCharacterRepo
	mercSaved     []byte
	mercRastaID   uint32
	mercSaveErr   error
	gcpErr        error
	gcp, pact     uint32
	findCID       uint32
	findName      string
	findErr       error
	saveIntErrFor string
}

func (m *covCCharRepoMerc) SaveMercenary(_ uint32, data []byte, rastaID uint32) error {
	m.mercSaved = data
	m.mercRastaID = rastaID
	return m.mercSaveErr
}

func (m *covCCharRepoMerc) UpdateGCPAndPact(_ uint32, gcp uint32, pact uint32) error {
	m.gcp, m.pact = gcp, pact
	return m.gcpErr
}

func (m *covCCharRepoMerc) FindByRastaID(_ int) (uint32, string, error) {
	return m.findCID, m.findName, m.findErr
}

func (m *covCCharRepoMerc) SaveInt(id uint32, column string, value int) error {
	if m.saveIntErrFor == column {
		return errNotFound
	}
	return m.mockCharacterRepo.SaveInt(id, column, value)
}

func covCNewMercServer() (*Server, *covCCharRepoMerc) {
	server := createMockServer()
	repo := &covCCharRepoMerc{mockCharacterRepo: newMockCharacterRepo()}
	server.charRepo = repo
	server.mercenaryRepo = &mockMercenaryRepo{}
	return server, repo
}

func TestCovC_SaveHunterNavi_ErrorPaths(t *testing.T) {
	t.Run("diff load error falls back to blank G7 buffer", func(t *testing.T) {
		server, repo := covCNewMercServer()
		server.erupeConfig.RealClientMode = cfg.G7
		repo.loadColumnErr = errNotFound
		s := createMockSession(1, server)
		handleMsgMhfSaveHunterNavi(s, &mhfpacket.MsgMhfSaveHunterNavi{AckHandle: 7, IsDataDiff: true, RawDataPayload: []byte{0, 0, 0, 0}})
		ack := readAck(t, s)
		if ack.AckHandle != 7 || ack.ErrorCode != 0 {
			t.Fatalf("ack = %+v", ack)
		}
		if got := len(repo.columns["hunternavi"]); got != hunterNaviSizeG7 {
			t.Errorf("saved navi length = %d, want %d", got, hunterNaviSizeG7)
		}
	})
	t.Run("diff save error", func(t *testing.T) {
		server, repo := covCNewMercServer()
		repo.saveErr = errNotFound
		s := createMockSession(1, server)
		handleMsgMhfSaveHunterNavi(s, &mhfpacket.MsgMhfSaveHunterNavi{AckHandle: 8, IsDataDiff: true, RawDataPayload: []byte{0, 0, 0, 0}})
		if ack := readAck(t, s); ack.ErrorCode != 0 || ack.AckHandle != 8 {
			t.Fatalf("ack = %+v", ack)
		}
	})
	t.Run("full save error", func(t *testing.T) {
		server, repo := covCNewMercServer()
		repo.saveErr = errNotFound
		s := createMockSession(1, server)
		handleMsgMhfSaveHunterNavi(s, &mhfpacket.MsgMhfSaveHunterNavi{AckHandle: 9, RawDataPayload: []byte{1, 2, 3}})
		if ack := readAck(t, s); ack.ErrorCode != 0 || ack.AckHandle != 9 {
			t.Fatalf("ack = %+v", ack)
		}
	})
}

func TestCovC_CreateMercenary_SaveError(t *testing.T) {
	server, repo := covCNewMercServer()
	server.mercenaryRepo = &mockMercenaryRepo{nextRastaID: 77}
	repo.saveIntErrFor = "rasta_id"
	s := createMockSession(1, server)
	handleMsgMhfCreateMercenary(s, &mhfpacket.MsgMhfCreateMercenary{AckHandle: 3})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Fatalf("expected fail ack, got %+v", ack)
	}
}

func TestCovC_CreateMercenary_ReturnsID(t *testing.T) {
	server, repo := covCNewMercServer()
	server.mercenaryRepo = &mockMercenaryRepo{nextRastaID: 77}
	s := createMockSession(1, server)
	handleMsgMhfCreateMercenary(s, &mhfpacket.MsgMhfCreateMercenary{AckHandle: 3})
	ack := readAck(t, s)
	if ack.ErrorCode != 0 || !bytes.Equal(ack.Payload, []byte{0, 0, 0, 77}) {
		t.Fatalf("ack = %+v", ack)
	}
	if repo.ints["rasta_id"] != 77 {
		t.Errorf("rasta_id = %d, want 77", repo.ints["rasta_id"])
	}
}

func TestCovC_SaveMercenary_Paths(t *testing.T) {
	t.Run("rasta zero and repo errors still ack", func(t *testing.T) {
		server, repo := covCNewMercServer()
		repo.mercSaveErr = errNotFound
		repo.gcpErr = errNotFound
		s := createMockSession(1, server)
		handleMsgMhfSaveMercenary(s, &mhfpacket.MsgMhfSaveMercenary{AckHandle: 4, GCP: 9, PactMercID: 3, MercData: make([]byte, 8)})
		if ack := readAck(t, s); ack.ErrorCode != 0 {
			t.Fatalf("ack = %+v", ack)
		}
		if repo.mercRastaID != 0 || len(repo.mercSaved) != 8 {
			t.Errorf("SaveMercenary got rasta=%d len=%d", repo.mercRastaID, len(repo.mercSaved))
		}
		if repo.gcp != 9 || repo.pact != 3 {
			t.Errorf("UpdateGCPAndPact got gcp=%d pact=%d", repo.gcp, repo.pact)
		}
	})
	t.Run("short payload skips mercenary save", func(t *testing.T) {
		server, repo := covCNewMercServer()
		s := createMockSession(1, server)
		handleMsgMhfSaveMercenary(s, &mhfpacket.MsgMhfSaveMercenary{AckHandle: 4, GCP: 1, MercData: []byte{1, 2}})
		readAck(t, s)
		if repo.mercSaved != nil {
			t.Error("SaveMercenary should not be called for < 4 bytes")
		}
	})
}

func TestCovC_ReadMercenaryW_FullResponse(t *testing.T) {
	server, repo := covCNewMercServer()
	repo.ints["pact_id"] = 5
	repo.ints["gcp"] = 1234
	repo.findCID = 99
	repo.findName = "Lender"
	repo.columns["savemercenary"] = []byte{0xAA, 0xBB}
	server.mercenaryRepo = &mockMercenaryRepo{loans: []MercenaryLoan{{Name: "Borrower", CharID: 55, PactID: 6}}}
	s := createMockSession(1, server)

	handleMsgMhfReadMercenaryW(s, &mhfpacket.MsgMhfReadMercenaryW{AckHandle: 1, Op: 0})
	ack := readAck(t, s)
	bf := byteframe.NewByteFrameFromBytes(ack.Payload)
	if n := bf.ReadUint8(); n != 1 {
		t.Fatalf("numLends = %d", n)
	}
	if pid := bf.ReadUint32(); pid != 5 {
		t.Errorf("pact id = %d", pid)
	}
	if cid := bf.ReadUint32(); cid != 99 {
		t.Errorf("cid = %d", cid)
	}
	bf.ReadBool()
	bf.ReadUint32()
	bf.ReadUint32()
	bf.ReadBytes(18)
	if n := bf.ReadUint8(); n != 1 {
		t.Fatalf("loans = %d", n)
	}
	if pid := bf.ReadUint32(); pid != 6 {
		t.Errorf("loan pact = %d", pid)
	}
	if cid := bf.ReadUint32(); cid != 55 {
		t.Errorf("loan cid = %d", cid)
	}
	bf.ReadUint32()
	bf.ReadUint32()
	bf.ReadBytes(18)
	if !bf.ReadBool() {
		t.Fatal("expected merc data flag")
	}
	if d := bf.ReadBytes(2); !bytes.Equal(d, []byte{0xAA, 0xBB}) {
		t.Errorf("merc data = %x", d)
	}
	if gcp := bf.ReadUint32(); gcp != 1234 {
		t.Errorf("gcp = %d", gcp)
	}
}

func TestCovC_ReadMercenaryW_ErrorsAndOp1(t *testing.T) {
	server, repo := covCNewMercServer()
	repo.readErr = errNotFound
	repo.loadColumnErr = errNotFound
	server.mercenaryRepo = &mockMercenaryRepo{loansErr: errNotFound}
	s := createMockSession(1, server)

	// Op 0 with every read failing: no lends, no loans, no data, gcp 0.
	handleMsgMhfReadMercenaryW(s, &mhfpacket.MsgMhfReadMercenaryW{AckHandle: 1, Op: 0})
	ack := readAck(t, s)
	want := []byte{0, 0, 0, 0, 0, 0, 0}
	if !bytes.Equal(ack.Payload, want) {
		t.Errorf("payload = %x, want %x", ack.Payload, want)
	}

	// Op 1 stops after the loans list.
	handleMsgMhfReadMercenaryW(s, &mhfpacket.MsgMhfReadMercenaryW{AckHandle: 2, Op: 1})
	ack = readAck(t, s)
	if !bytes.Equal(ack.Payload, []byte{0, 0}) {
		t.Errorf("op1 payload = %x", ack.Payload)
	}
}

func TestCovC_ReadMercenaryW_FindError(t *testing.T) {
	server, repo := covCNewMercServer()
	repo.ints["pact_id"] = 5
	repo.findErr = errNotFound
	s := createMockSession(1, server)
	handleMsgMhfReadMercenaryW(s, &mhfpacket.MsgMhfReadMercenaryW{AckHandle: 1, Op: 5})
	ack := readAck(t, s)
	// 1 + 4 + 4 + 1 + 4 + 4 + 18 bytes for the single lend, nothing else for Op 5.
	if len(ack.Payload) != 36 || ack.Payload[0] != 1 {
		t.Errorf("payload len = %d first = %d", len(ack.Payload), ack.Payload[0])
	}
}

func TestCovC_ReadMercenaryM_LoadError(t *testing.T) {
	server, repo := covCNewMercServer()
	repo.loadColumnErr = errNotFound
	s := createMockSession(1, server)
	handleMsgMhfReadMercenaryM(s, &mhfpacket.MsgMhfReadMercenaryM{AckHandle: 1, CharID: 2})
	if ack := readAck(t, s); !bytes.Equal(ack.Payload, []byte{0}) {
		t.Errorf("payload = %x", ack.Payload)
	}
}

func TestCovC_ContractMercenary_Errors(t *testing.T) {
	for _, op := range []uint8{0, 1, 2} {
		server, repo := covCNewMercServer()
		repo.saveErr = errNotFound
		s := createMockSession(1, server)
		handleMsgMhfContractMercenary(s, &mhfpacket.MsgMhfContractMercenary{AckHandle: uint32(op) + 1, Op: op, CID: 3, PactMercID: 4})
		ack := readAck(t, s)
		if ack.ErrorCode != 0 || ack.AckHandle != uint32(op)+1 {
			t.Errorf("op %d ack = %+v", op, ack)
		}
	}
}

// covCBuildAirouSave builds the decompressed otomoairou layout the save
// handler parses: count, then (len, id, exists, body) per cat, then a trailer.
func covCBuildAirouSave(cats []struct {
	id     uint32
	exists bool
	body   []byte
}, trailer []byte) []byte {
	bf := byteframe.NewByteFrame()
	bf.WriteUint8(uint8(len(cats)))
	for _, c := range cats {
		bf.WriteUint32(uint32(len(c.body) + 5))
		bf.WriteUint32(c.id)
		bf.WriteBool(c.exists)
		bf.WriteBytes(c.body)
	}
	bf.WriteBytes(trailer)
	return bf.Data()
}

func TestCovC_SaveOtomoAirou(t *testing.T) {
	raw := covCBuildAirouSave([]struct {
		id     uint32
		exists bool
		body   []byte
	}{
		{0, true, []byte{1, 2, 3}},     // new cat: gets an ID from the repo
		{11, false, []byte{4, 5, 6}},   // deleted cat: dropped
		{12, true, []byte{7, 8, 9, 0}}, // kept as-is
	}, []byte{0xEE, 0xFF})
	comp, err := nullcomp.Compress(raw)
	if err != nil {
		t.Fatal(err)
	}

	server, repo := covCNewMercServer()
	server.mercenaryRepo = &mockMercenaryRepo{nextAirouID: 500}
	s := createMockSession(1, server)
	handleMsgMhfSaveOtomoAirou(s, &mhfpacket.MsgMhfSaveOtomoAirou{AckHandle: 1, RawDataPayload: append([]byte{0x01}, comp...)})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Fatalf("ack = %+v", ack)
	}

	saved := repo.columns["otomoairou"]
	if len(saved) == 0 || saved[0] != 0x01 {
		t.Fatalf("saved = %x", saved)
	}
	decomp, err := nullcomp.Decompress(saved[1:])
	if err != nil {
		t.Fatal(err)
	}
	bf := byteframe.NewByteFrameFromBytes(decomp)
	if n := bf.ReadUint8(); n != 2 {
		t.Fatalf("cats kept = %d, want 2", n)
	}
	bf.ReadUint32()
	if id := bf.ReadUint32(); id != 500 {
		t.Errorf("first cat id = %d, want 500", id)
	}
	bf.ReadBool()
	bf.ReadBytes(3)
	bf.ReadUint32()
	if id := bf.ReadUint32(); id != 12 {
		t.Errorf("second cat id = %d, want 12", id)
	}
	bf.ReadBool()
	bf.ReadBytes(4)
	if tr := bf.ReadBytes(2); !bytes.Equal(tr, []byte{0xEE, 0xFF}) {
		t.Errorf("trailer = %x", tr)
	}
}

func TestCovC_SaveOtomoAirou_ShortAndIDError(t *testing.T) {
	server, repo := covCNewMercServer()
	s := createMockSession(1, server)
	handleMsgMhfSaveOtomoAirou(s, &mhfpacket.MsgMhfSaveOtomoAirou{AckHandle: 1, RawDataPayload: []byte{1}})
	readAck(t, s)
	if _, ok := repo.columns["otomoairou"]; ok {
		t.Error("short payload must not be saved")
	}

	raw := covCBuildAirouSave([]struct {
		id     uint32
		exists bool
		body   []byte
	}{{0, true, []byte{1}}}, nil)
	comp, _ := nullcomp.Compress(raw)
	server.mercenaryRepo = &mockMercenaryRepo{airouIDErr: errors.New("seq")}
	handleMsgMhfSaveOtomoAirou(s, &mhfpacket.MsgMhfSaveOtomoAirou{AckHandle: 2, RawDataPayload: append([]byte{1}, comp...)})
	if ack := readAck(t, s); ack.AckHandle != 2 || ack.ErrorCode != 0 {
		t.Fatalf("ack = %+v", ack)
	}
	if _, ok := repo.columns["otomoairou"]; ok {
		t.Error("airou ID failure must not save")
	}
}

func covCGuildAirouBlob(t *testing.T, cats []Airou) []byte {
	t.Helper()
	comp, err := nullcomp.Compress(buildCatBytes(cats))
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte{1}, comp...)
}

func TestCovC_EnumerateAiroulist(t *testing.T) {
	server, _ := covCNewMercServer()
	server.erupeConfig.GameplayOptions.TreasureHuntPartnyaCooldown = 60
	server.guildRepo = &mockGuildRepo{guild: &Guild{ID: 3}}
	server.mercenaryRepo = &mockMercenaryRepo{
		catUsages: []GuildHuntCatUsage{
			// Cat 2 left 10s ago: still in its 60s cooldown, so it is banned.
			{CatsUsed: "2", Start: TimeAdjusted().Add(-10 * time.Second)},
			// Cat 1 left a day ago: its cooldown is over, so it is offered.
			{CatsUsed: "1", Start: TimeAdjusted().Add(-24 * time.Hour)},
		},
		guildAirou: [][]byte{
			nil,          // skipped: empty
			{0x00, 0x01}, // skipped: no cats flag
			covCGuildAirouBlob(t, []Airou{
				{ID: 1, Name: []byte("Hunter"), Task: 4, Personality: 2, Class: 3, Experience: 900, WeaponType: 6, WeaponID: 42},
				{ID: 2, Name: []byte("Banned"), Task: 4},
				{ID: 3, Name: []byte("Idle"), Task: 1},
			}),
		},
	}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateAiroulist(s, &mhfpacket.MsgMhfEnumerateAiroulist{AckHandle: 1})
	ack := readAck(t, s)
	bf := byteframe.NewByteFrameFromBytes(ack.Payload)
	if n := bf.ReadUint16(); n != 1 {
		t.Fatalf("count = %d, want 1", n)
	}
	bf.ReadUint16()
	if id := bf.ReadUint32(); id != 1 {
		t.Errorf("id = %d", id)
	}
	if name := bf.ReadBytes(18); !bytes.HasPrefix(name, []byte("Hunter")) {
		t.Errorf("name = %q", name)
	}
	if exp := bf.ReadUint32(); exp != 900 {
		t.Errorf("exp = %d", exp)
	}
	if p := bf.ReadUint8(); p != 2 {
		t.Errorf("personality = %d", p)
	}
	if c := bf.ReadUint8(); c != 3 {
		t.Errorf("class = %d", c)
	}
	if wt := bf.ReadUint8(); wt != 6 {
		t.Errorf("weapon type = %d", wt)
	}
	if wid := bf.ReadUint16(); wid != 42 {
		t.Errorf("weapon id = %d", wid)
	}
}

func TestCovC_GetGuildAirouList_Errors(t *testing.T) {
	cases := []struct {
		name  string
		guild *mockGuildRepo
		merc  *mockMercenaryRepo
	}{
		{"guild error", &mockGuildRepo{getErr: errNotFound}, &mockMercenaryRepo{}},
		{"no guild", &mockGuildRepo{}, &mockMercenaryRepo{}},
		{"usage error", &mockGuildRepo{guild: &Guild{ID: 1}}, &mockMercenaryRepo{catUsagesErr: errNotFound}},
		{"airou error", &mockGuildRepo{guild: &Guild{ID: 1}}, &mockMercenaryRepo{guildAirouErr: errNotFound}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := covCNewMercServer()
			server.guildRepo = tc.guild
			server.mercenaryRepo = tc.merc
			s := createMockSession(1, server)
			if got := getGuildAirouList(s); len(got) != 0 {
				t.Errorf("got %d cats, want 0", len(got))
			}
			handleMsgMhfEnumerateAiroulist(s, &mhfpacket.MsgMhfEnumerateAiroulist{AckHandle: 1})
			if ack := readAck(t, s); !bytes.Equal(ack.Payload, []byte{0, 0, 0, 0}) {
				t.Errorf("payload = %x", ack.Payload)
			}
		})
	}
}
