package channelserver

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/mhfitem"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// ---------------------------------------------------------------------------
// Shared CovB helpers (used by the *_coverage_test.go files of the guild /
// festa handlers).
// ---------------------------------------------------------------------------

var errCovB = errors.New("covB injected error")

// covBAckResult is a decoded MsgSysAck.
type covBAckResult struct {
	handle uint32
	buf    bool
	code   uint8
	data   []byte
}

// covBReadAck pops the next queued packet and decodes it as a MsgSysAck.
func covBReadAck(t *testing.T, s *Session) covBAckResult {
	t.Helper()
	select {
	case p := <-s.sendPackets:
		raw := p.data
		if len(raw) < 10 {
			t.Fatalf("ack too short: %d bytes", len(raw))
		}
		r := covBAckResult{
			handle: binary.BigEndian.Uint32(raw[2:6]),
			buf:    raw[6] != 0,
			code:   raw[7],
		}
		if r.buf {
			n := int(binary.BigEndian.Uint16(raw[8:10]))
			off := 10
			if n == 0xFFFF {
				n = int(binary.BigEndian.Uint32(raw[10:14]))
				off = 14
			}
			if off+n > len(raw) {
				t.Fatalf("ack data len %d exceeds packet", n)
			}
			r.data = raw[off : off+n]
		} else {
			r.data = raw[10:14]
		}
		return r
	default:
		t.Fatal("no packet queued")
	}
	return covBAckResult{}
}

// covBNoPacket asserts that no packet was queued.
func covBNoPacket(t *testing.T, s *Session) {
	t.Helper()
	select {
	case <-s.sendPackets:
		t.Fatal("unexpected packet queued")
	default:
	}
}

// covBGuildRepo extends mockGuildRepo with configurable behaviour for the
// methods that the base mock stubs out.
type covBGuildRepo struct {
	*mockGuildRepo

	guilds     []*Guild
	listAllErr error

	alliances        []*GuildAlliance
	listAlliancesErr error

	createID    int32
	createErr   error
	createdName string

	arrangeErr error
	arranged   []uint32

	itemBox        []byte
	itemBoxErr     error
	savedItemBox   []byte
	saveItemBoxErr error

	returnGuildID  uint32
	returnGuildErr error
	returnType     uint8
	returnTemplate string
	addMemberErr   error
	addedMember    [2]uint32

	applicants       []*GuildMember
	applicantsErr    error
	membersByGuild   map[uint32][]*GuildMember
	membersErrByID   map[uint32]error
	rolloverErr      error
	rolloverCalled   bool
	setRecruiterErr  error
	recruiterSet     *bool
	setRecruitingErr error
	recruitingSet    *bool
	pugiOutfitsErr   error
	pugiOutfits      uint32
	dailyRPErr       error
	dailyRP          uint16
	exchangeBalance  uint32
	exchangeErr      error
	exchangedRP      uint16
	rankRPErr        error
	rankRP           uint16
	eventRPErr       error
	eventRP          uint16
	roomRP           uint16
	roomRPErr        error
	setRoomRPErr     error
	setRoomRP        *uint16
	addRoomRPErr     error
	addedRoomRP      uint16
	roomExpiryErr    error
	roomExpirySet    bool
}

func newCovBGuildRepo() *covBGuildRepo {
	return &covBGuildRepo{mockGuildRepo: &mockGuildRepo{}}
}

func (m *covBGuildRepo) ListAll() ([]*Guild, error) { return m.guilds, m.listAllErr }
func (m *covBGuildRepo) ListAlliances() ([]*GuildAlliance, error) {
	return m.alliances, m.listAlliancesErr
}
func (m *covBGuildRepo) Create(_ uint32, name string) (int32, error) {
	m.createdName = name
	return m.createID, m.createErr
}
func (m *covBGuildRepo) ArrangeCharacters(ids []uint32) error {
	m.arranged = ids
	return m.arrangeErr
}
func (m *covBGuildRepo) GetItemBox(_ uint32) ([]byte, error) { return m.itemBox, m.itemBoxErr }
func (m *covBGuildRepo) SaveItemBox(_ uint32, data []byte) error {
	m.savedItemBox = data
	return m.saveItemBoxErr
}
func (m *covBGuildRepo) FindOrCreateReturnGuild(rt uint8, tmpl string) (uint32, error) {
	m.returnType = rt
	m.returnTemplate = tmpl
	return m.returnGuildID, m.returnGuildErr
}
func (m *covBGuildRepo) AddMember(guildID, charID uint32) error {
	m.addedMember = [2]uint32{guildID, charID}
	return m.addMemberErr
}
func (m *covBGuildRepo) GetMembers(guildID uint32, applicants bool) ([]*GuildMember, error) {
	if applicants {
		return m.applicants, m.applicantsErr
	}
	if m.membersErrByID != nil {
		if err, ok := m.membersErrByID[guildID]; ok {
			return nil, err
		}
	}
	if m.membersByGuild != nil {
		return m.membersByGuild[guildID], nil
	}
	return m.mockGuildRepo.GetMembers(guildID, applicants)
}
func (m *covBGuildRepo) RolloverDailyRP(_ uint32, _ time.Time) error {
	m.rolloverCalled = true
	return m.rolloverErr
}
func (m *covBGuildRepo) SetRecruiter(_ uint32, allowed bool) error {
	m.recruiterSet = &allowed
	return m.setRecruiterErr
}
func (m *covBGuildRepo) SetRecruiting(_ uint32, recruiting bool) error {
	m.recruitingSet = &recruiting
	return m.setRecruitingErr
}
func (m *covBGuildRepo) SetPugiOutfits(_ uint32, outfits uint32) error {
	m.pugiOutfits = outfits
	return m.pugiOutfitsErr
}
func (m *covBGuildRepo) AddMemberDailyRP(_ uint32, amount uint16) error {
	m.dailyRP = amount
	return m.dailyRPErr
}
func (m *covBGuildRepo) ExchangeEventRP(_ uint32, amount uint16) (uint32, error) {
	m.exchangedRP = amount
	return m.exchangeBalance, m.exchangeErr
}
func (m *covBGuildRepo) AddRankRP(_ uint32, amount uint16) error {
	m.rankRP = amount
	return m.rankRPErr
}
func (m *covBGuildRepo) AddEventRP(_ uint32, amount uint16) error {
	m.eventRP = amount
	return m.eventRPErr
}
func (m *covBGuildRepo) GetRoomRP(_ uint32) (uint16, error) { return m.roomRP, m.roomRPErr }
func (m *covBGuildRepo) SetRoomRP(_ uint32, rp uint16) error {
	m.setRoomRP = &rp
	return m.setRoomRPErr
}
func (m *covBGuildRepo) AddRoomRP(_ uint32, amount uint16) error {
	m.addedRoomRP = amount
	return m.addRoomRPErr
}
func (m *covBGuildRepo) SetRoomExpiry(_ uint32, _ time.Time) error {
	m.roomExpirySet = true
	return m.roomExpiryErr
}

// covBServer returns a mock server wired with a covBGuildRepo.
func covBServer(mode cfg.Mode) (*Server, *covBGuildRepo) {
	server := createMockServer()
	server.erupeConfig.RealClientMode = mode
	server.erupeConfig.GameplayOptions.ClanMemberLimits = [][]uint8{{0, 30}}
	repo := newCovBGuildRepo()
	server.guildRepo = repo
	return server, repo
}

// ---------------------------------------------------------------------------
// handleMsgMhfCreateGuild
// ---------------------------------------------------------------------------

func TestCovB_CreateGuild(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.createID = 77
		s := createMockSession(1, server)
		handleMsgMhfCreateGuild(s, &mhfpacket.MsgMhfCreateGuild{AckHandle: 5, Name: "Hunters"})
		ack := covBReadAck(t, s)
		if ack.buf || ack.code != 0 || ack.handle != 5 {
			t.Fatalf("unexpected ack %+v", ack)
		}
		if got := binary.BigEndian.Uint32(ack.data); got != 77 {
			t.Errorf("guild id = %d, want 77", got)
		}
		if repo.createdName != "Hunters" {
			t.Errorf("created name = %q", repo.createdName)
		}
	})
	t.Run("error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.createErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfCreateGuild(s, &mhfpacket.MsgMhfCreateGuild{AckHandle: 5, Name: "X"})
		ack := covBReadAck(t, s)
		if ack.code != 1 {
			t.Fatalf("expected fail ack, got code %d", ack.code)
		}
		if got := binary.BigEndian.Uint32(ack.data); got != 0x01010101 {
			t.Errorf("fail payload = %#x", got)
		}
	})
}

// ---------------------------------------------------------------------------
// handleMsgMhfArrangeGuildMember
// ---------------------------------------------------------------------------

func TestCovB_ArrangeGuildMember(t *testing.T) {
	tests := []struct {
		name       string
		leader     uint32
		arrangeErr error
		wantCode   uint8
		wantCalled bool
	}{
		{"leader success", 1, nil, 0, true},
		{"leader repo error", 1, errCovB, 1, true},
		{"not leader", 2, nil, 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, repo := covBServer(cfg.ZZ)
			repo.guild = &Guild{ID: 10, GuildLeader: GuildLeader{LeaderCharID: tt.leader}}
			repo.arrangeErr = tt.arrangeErr
			s := createMockSession(1, server)
			handleMsgMhfArrangeGuildMember(s, &mhfpacket.MsgMhfArrangeGuildMember{
				AckHandle: 1, GuildID: 10, CharIDs: []uint32{3, 2, 1},
			})
			ack := covBReadAck(t, s)
			if ack.code != tt.wantCode {
				t.Errorf("code = %d, want %d", ack.code, tt.wantCode)
			}
			if (repo.arranged != nil) != tt.wantCalled {
				t.Errorf("arrange called = %v, want %v", repo.arranged != nil, tt.wantCalled)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// handleMsgMhfEnumerateGuildMember
// ---------------------------------------------------------------------------

func TestCovB_EnumerateGuildMember_Alliance(t *testing.T) {
	for _, mode := range []cfg.Mode{cfg.ZZ, cfg.F5} {
		server, repo := covBServer(mode)
		repo.guild = &Guild{ID: 20, AllianceID: 5, RPResetAt: time.Time{}}
		repo.membersByGuild = map[uint32][]*GuildMember{
			20: {
				{CharID: 2, OrderIndex: 2, HR: 50, GR: 10, WeaponID: 9, WeaponType: 1, Name: "B", LastLogin: 200, RPToday: 3, RPYesterday: 4},
				{CharID: 1, OrderIndex: 1, HR: 60, GR: 20, WeaponID: 8, WeaponType: 0, Name: "A", LastLogin: 100, RPToday: 1, RPYesterday: 2},
			},
			10: {{CharID: 100}, {CharID: 101}},
			30: {{CharID: 300}},
		}
		repo.alliance = &GuildAlliance{ID: 5, TotalMembers: 6, ParentGuildID: 10, SubGuild1ID: 20, SubGuild2ID: 30}
		repo.rolloverErr = errCovB
		s := createMockSession(1, server)

		handleMsgMhfEnumerateGuildMember(s, &mhfpacket.MsgMhfEnumerateGuildMember{AckHandle: 1, GuildID: 0})
		ack := covBReadAck(t, s)
		if ack.code != 0 {
			t.Fatalf("mode %v: code = %d", mode, ack.code)
		}
		if !repo.rolloverCalled {
			t.Errorf("mode %v: expected daily RP rollover", mode)
		}
		bf := byteframe.NewByteFrameFromBytes(ack.data)
		if n := bf.ReadUint16(); n != 2 {
			t.Fatalf("member count = %d", n)
		}
		// Sorted by OrderIndex: char 1 first.
		if id := bf.ReadUint32(); id != 1 {
			t.Errorf("first member = %d, want 1", id)
		}
		if hr := bf.ReadUint16(); hr != 60 {
			t.Errorf("hr = %d", hr)
		}
		if mode >= cfg.G10 {
			if gr := bf.ReadUint16(); gr != 20 {
				t.Errorf("gr = %d", gr)
			}
		}
		weapon := bf.ReadUint16()
		if mode >= cfg.ZZ && weapon != 8 {
			t.Errorf("weapon = %d, want 8", weapon)
		}
		if mode < cfg.ZZ && weapon != 0 {
			t.Errorf("weapon = %d, want 0 (workaround)", weapon)
		}
		if b := bf.ReadUint8(); b != 6 {
			t.Errorf("melee marker = %d, want 6", b)
		}
		bf.ReadUint16() // order
		bf.ReadBool()
		bf.ReadBytes(uint(bf.ReadUint8()))
		// second member (ranged)
		bf.ReadUint32()
		bf.ReadUint16()
		if mode >= cfg.G10 {
			bf.ReadUint16()
		}
		bf.ReadUint16()
		if b := bf.ReadUint8(); b != 7 {
			t.Errorf("ranged marker = %d, want 7", b)
		}
		bf.ReadUint16()
		bf.ReadBool()
		bf.ReadBytes(uint(bf.ReadUint8()))
		if ll := bf.ReadUint32(); ll != 100 {
			t.Errorf("last login = %d", ll)
		}
		bf.ReadUint32()
		if other := bf.ReadUint16(); other != 4 {
			t.Errorf("alliance other members = %d, want 4", other)
		}
		got := []uint32{bf.ReadUint32(), bf.ReadUint32(), bf.ReadUint32()}
		want := []uint32{100, 101, 300}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("alliance member %d = %d, want %d", i, got[i], want[i])
			}
		}
		if rp := bf.ReadUint16(); rp != 1 {
			t.Errorf("rp today = %d", rp)
		}
	}
}

func TestCovB_EnumerateGuildMember_AllianceMemberErrors(t *testing.T) {
	for _, failID := range []uint32{10, 20, 30} {
		server, repo := covBServer(cfg.ZZ)
		// Guild 40 is not part of the alliance IDs so all three lookups happen.
		repo.guild = &Guild{ID: 40, AllianceID: 5, RPResetAt: time.Now().Add(48 * time.Hour)}
		repo.membersByGuild = map[uint32][]*GuildMember{40: {{CharID: 1}}}
		repo.membersErrByID = map[uint32]error{failID: errCovB}
		repo.alliance = &GuildAlliance{ID: 5, TotalMembers: 3, ParentGuildID: 10, SubGuild1ID: 20, SubGuild2ID: 30}
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuildMember(s, &mhfpacket.MsgMhfEnumerateGuildMember{AckHandle: 1, GuildID: 40})
		ack := covBReadAck(t, s)
		if ack.code != 1 {
			t.Errorf("fail on guild %d: code = %d, want 1", failID, ack.code)
		}
		if repo.rolloverCalled {
			t.Error("rollover should not happen when reset is in the future")
		}
	}
}

func TestCovB_EnumerateGuildMember_ErrorPaths(t *testing.T) {
	t.Run("applicant", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 20}
		repo.hasAppResult = true
		repo.hasAppErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuildMember(s, &mhfpacket.MsgMhfEnumerateGuildMember{AckHandle: 1})
		ack := covBReadAck(t, s)
		if len(ack.data) != 2 || ack.code != 0 {
			t.Errorf("unexpected ack %+v", ack)
		}
	})
	t.Run("prev guild lookup error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.getErr = errCovB
		s := createMockSession(1, server)
		s.prevGuildID = 99
		handleMsgMhfEnumerateGuildMember(s, &mhfpacket.MsgMhfEnumerateGuildMember{AckHandle: 1})
		ack := covBReadAck(t, s)
		if len(ack.data) != 2 {
			t.Errorf("data len = %d, want 2", len(ack.data))
		}
	})
	t.Run("no guild", func(t *testing.T) {
		server, _ := covBServer(cfg.ZZ)
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuildMember(s, &mhfpacket.MsgMhfEnumerateGuildMember{AckHandle: 1})
		ack := covBReadAck(t, s)
		if len(ack.data) != 2 || ack.code != 0 {
			t.Errorf("unexpected ack %+v", ack)
		}
	})
	t.Run("members error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 20, RPResetAt: time.Now().Add(48 * time.Hour)}
		repo.membersErrByID = map[uint32]error{20: errCovB}
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuildMember(s, &mhfpacket.MsgMhfEnumerateGuildMember{AckHandle: 1, GuildID: 20})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d, want 1", ack.code)
		}
	})
	t.Run("alliance error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 20, RPResetAt: time.Now().Add(48 * time.Hour)}
		repo.membersByGuild = map[uint32][]*GuildMember{20: {}}
		repo.getAllianceErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuildMember(s, &mhfpacket.MsgMhfEnumerateGuildMember{AckHandle: 1, GuildID: 20})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d, want 1", ack.code)
		}
	})
}

// ---------------------------------------------------------------------------
// handleMsgMhfGetGuildManageRight
// ---------------------------------------------------------------------------

func TestCovB_GetGuildManageRight(t *testing.T) {
	t.Run("prev guild with members", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 7, MemberCount: 2}
		repo.membersByGuild = map[uint32][]*GuildMember{7: {
			{CharID: 1, Recruiter: true}, {CharID: 2},
		}}
		s := createMockSession(1, server)
		s.prevGuildID = 7
		handleMsgMhfGetGuildManageRight(s, &mhfpacket.MsgMhfGetGuildManageRight{AckHandle: 1})
		ack := covBReadAck(t, s)
		if s.prevGuildID != 0 {
			t.Error("prevGuildID should be reset")
		}
		bf := byteframe.NewByteFrameFromBytes(ack.data)
		if n := bf.ReadUint32(); n != 2 {
			t.Fatalf("count = %d", n)
		}
		if id := bf.ReadUint32(); id != 1 {
			t.Errorf("char = %d", id)
		}
		if !bf.ReadBool() {
			t.Error("recruiter flag should be true")
		}
	})
	t.Run("prev guild missing", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 7}
		s := createMockSession(1, server)
		s.prevGuildID = 8 // GetByID(8) -> not found
		handleMsgMhfGetGuildManageRight(s, &mhfpacket.MsgMhfGetGuildManageRight{AckHandle: 1})
		ack := covBReadAck(t, s)
		if len(ack.data) != 4 {
			t.Errorf("data len = %d", len(ack.data))
		}
	})
	t.Run("members error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 7, MemberCount: 9}
		repo.membersErrByID = map[uint32]error{7: errCovB}
		s := createMockSession(1, server)
		handleMsgMhfGetGuildManageRight(s, &mhfpacket.MsgMhfGetGuildManageRight{AckHandle: 1})
		ack := covBReadAck(t, s)
		if len(ack.data) != 4 || binary.BigEndian.Uint32(ack.data) != 0 {
			t.Errorf("unexpected data %x", ack.data)
		}
	})
}

// ---------------------------------------------------------------------------
// handleMsgMhfGetUdGuildMapInfo
// ---------------------------------------------------------------------------

func covBMapTiles() []Tile {
	return []Tile{
		{ID: 101, NextID: 102, Type: 1, PointsReq: 0, BranchIndex: 1},
		{ID: 102, NextID: 103, Type: 0, PointsReq: 100, BranchIndex: 2},
		{ID: 103, Type: 2, PointsReq: 100, BranchIndex: 3},
	}
}

func TestCovB_GetUdGuildMapInfo_PrevAndCurrent(t *testing.T) {
	maps := InterceptionMaps{
		Maps: []MapData{
			{ID: 1, NextID: 2, Points: map[uint16]int32{0: 1000}, Tiles: covBMapTiles()},
			{ID: 2, NextID: 3, Points: map[uint16]int32{0: 150}, Tiles: covBMapTiles()},
			{ID: 3, NextID: 4, Points: map[uint16]int32{0: 5000}, Tiles: covBMapTiles()},
		},
		Branches: []MapBranch{{MapIndex: 1, ItemType: 26, Quantity: 2000, TileIndex1: 1, TileIndex2: 99, ChestType: 2}},
	}
	data, err := json.Marshal(maps)
	if err != nil {
		t.Fatal(err)
	}
	server, repo := covBServer(cfg.ZZ)
	repo.guild = &Guild{ID: 1}
	repo.hasAppErr = errCovB
	repo.interceptionMapsData = data
	s := createMockSession(1, server)

	handleMsgMhfGetUdGuildMapInfo(s, &mhfpacket.MsgMhfGetUdGuildMapInfo{AckHandle: 1})
	ack := covBReadAck(t, s)
	bf := byteframe.NewByteFrameFromBytes(ack.data)
	if e := bf.ReadUint8(); e != 0 {
		t.Fatalf("error byte = %d", e)
	}
	if n := bf.ReadUint8(); n != 3 {
		t.Fatalf("map count = %d", n)
	}
	for i := 0; i < 3; i++ {
		bf.ReadBytes(8 + 23*64)
	}
	if nb := bf.ReadUint16(); nb != 1 {
		t.Fatalf("branches = %d", nb)
	}
	bf.ReadBytes(4 + 1 + 2 + 2 + 2 + 2 + 1)
	if progCount := bf.ReadUint8(); progCount != 2 {
		t.Fatalf("progress count = %d, want 2 (curr+prev)", progCount)
	}
	// Current map progress (map 2, 150 points).
	if id := bf.ReadUint32(); id != 2 {
		t.Errorf("current map = %d, want 2", id)
	}
	bf.ReadUint16()
	if nt := bf.ReadUint8(); nt != 3 {
		t.Fatalf("tile count = %d", nt)
	}
	tileProgress := func() (int32, bool) {
		pts := bf.ReadInt32()
		bf.ReadBytes(4 + 2*6 + 2)
		return pts, bf.ReadBool()
	}
	if pts, claimed := tileProgress(); pts != 0 || !claimed {
		t.Errorf("start tile = (%d,%v)", pts, claimed)
	}
	if pts, claimed := tileProgress(); pts != 100 || !claimed {
		t.Errorf("second tile = (%d,%v), want (100,true)", pts, claimed)
	}
	if pts, claimed := tileProgress(); pts != 50 || claimed {
		t.Errorf("last tile = (%d,%v), want (50,false)", pts, claimed)
	}
	// Previous map progress (map 1, fully claimed).
	if id := bf.ReadUint32(); id != 1 {
		t.Errorf("prev map = %d, want 1", id)
	}
	bf.ReadUint16()
	bf.ReadUint8()
	tileProgress()
	if pts, claimed := tileProgress(); pts != 100 || !claimed {
		t.Errorf("prev second tile = (%d,%v)", pts, claimed)
	}
	if pts, claimed := tileProgress(); pts != 100 || !claimed {
		t.Errorf("prev last tile = (%d,%v)", pts, claimed)
	}
	// map 3 completed (2 claimed), current 1, prev 2.
	if tc := bf.ReadUint32(); tc != 5 {
		t.Errorf("tiles claimed = %d, want 5", tc)
	}
}

func TestCovB_GetUdGuildMapInfo_Errors(t *testing.T) {
	t.Run("repo error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.interceptionMapsErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfGetUdGuildMapInfo(s, &mhfpacket.MsgMhfGetUdGuildMapInfo{AckHandle: 1})
		if ack := covBReadAck(t, s); len(ack.data) != 1 || ack.data[0] != 0xFF {
			t.Errorf("data = %x", ack.data)
		}
	})
	t.Run("bad json", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.interceptionMapsData = []byte("{not json")
		s := createMockSession(1, server)
		handleMsgMhfGetUdGuildMapInfo(s, &mhfpacket.MsgMhfGetUdGuildMapInfo{AckHandle: 1})
		if ack := covBReadAck(t, s); len(ack.data) != 1 || ack.data[0] != 0xFF {
			t.Errorf("data = %x", ack.data)
		}
	})
}

// ---------------------------------------------------------------------------
// Guild item box
// ---------------------------------------------------------------------------

func TestCovB_GuildItems(t *testing.T) {
	stack := mhfitem.MHFItemStack{WarehouseID: 9, Item: mhfitem.MHFItem{ItemID: 123}, Quantity: 4}
	serialized := mhfitem.SerializeWarehouseItems([]mhfitem.MHFItemStack{stack})

	t.Run("enumerate parses box", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.itemBox = serialized
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuildItem(s, &mhfpacket.MsgMhfEnumerateGuildItem{AckHandle: 1, GuildID: 1})
		ack := covBReadAck(t, s)
		bf := byteframe.NewByteFrameFromBytes(ack.data)
		if n := bf.ReadUint16(); n != 1 {
			t.Fatalf("stacks = %d", n)
		}
		bf.ReadUint16()
		item := mhfitem.ReadWarehouseItem(bf)
		if item.Item.ItemID != 123 || item.Quantity != 4 {
			t.Errorf("item = %+v", item)
		}
	})
	t.Run("get error returns nil", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.itemBoxErr = errCovB
		s := createMockSession(1, server)
		if items := guildGetItems(s, 1); items != nil {
			t.Errorf("items = %v, want nil", items)
		}
	})
	t.Run("update save error still acks", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.itemBox = serialized
		repo.saveItemBoxErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfUpdateGuildItem(s, &mhfpacket.MsgMhfUpdateGuildItem{AckHandle: 1, GuildID: 1})
		if ack := covBReadAck(t, s); ack.code != 0 {
			t.Errorf("code = %d", ack.code)
		}
		if repo.savedItemBox == nil {
			t.Error("SaveItemBox not called")
		}
	})
}

// ---------------------------------------------------------------------------
// handleMsgMhfUpdateGuildIcon
// ---------------------------------------------------------------------------

func TestCovB_UpdateGuildIcon_Errors(t *testing.T) {
	t.Run("membership error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.getMemberErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfUpdateGuildIcon(s, &mhfpacket.MsgMhfUpdateGuildIcon{AckHandle: 1, GuildID: 1})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d", ack.code)
		}
	})
	t.Run("save error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.membership = &GuildMember{CharID: 1, IsLeader: true, OrderIndex: 1}
		repo.saveErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfUpdateGuildIcon(s, &mhfpacket.MsgMhfUpdateGuildIcon{
			AckHandle: 1, GuildID: 1,
			IconParts: []mhfpacket.GuildIconMsgPart{{Index: 1, ID: 2, Red: 3}},
		})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d", ack.code)
		}
		if repo.guild.Icon == nil || len(repo.guild.Icon.Parts) != 1 || repo.guild.Icon.Parts[0].Red != 3 {
			t.Errorf("icon not applied: %+v", repo.guild.Icon)
		}
	})
}

// ---------------------------------------------------------------------------
// handleMsgMhfEntryRookieGuild
// ---------------------------------------------------------------------------

func TestCovB_EntryRookieGuild(t *testing.T) {
	t.Run("return guild success", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.returnGuildID = 55
		s := createMockSession(3, server)
		handleMsgMhfEntryRookieGuild(s, &mhfpacket.MsgMhfEntryRookieGuild{AckHandle: 1, Unk: 1})
		ack := covBReadAck(t, s)
		if ack.code != 0 || binary.BigEndian.Uint32(ack.data) != 55 {
			t.Errorf("ack = %+v", ack)
		}
		if repo.returnType != 2 {
			t.Errorf("return type = %d, want 2", repo.returnType)
		}
		if repo.addedMember != [2]uint32{55, 3} {
			t.Errorf("added = %v", repo.addedMember)
		}
	})
	t.Run("find error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.returnGuildErr = errCovB
		s := createMockSession(3, server)
		handleMsgMhfEntryRookieGuild(s, &mhfpacket.MsgMhfEntryRookieGuild{AckHandle: 1})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d", ack.code)
		}
		if repo.returnType != 1 {
			t.Errorf("return type = %d, want 1", repo.returnType)
		}
	})
	t.Run("add member error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.returnGuildID = 8
		repo.addMemberErr = errCovB
		s := createMockSession(3, server)
		handleMsgMhfEntryRookieGuild(s, &mhfpacket.MsgMhfEntryRookieGuild{AckHandle: 1})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d", ack.code)
		}
	})
}

// ---------------------------------------------------------------------------
// handleMsgMhfGenerateUdGuildMap
// ---------------------------------------------------------------------------

func TestCovB_GenerateUdGuildMap(t *testing.T) {
	t.Run("no guild", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.getErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfGenerateUdGuildMap(s, &mhfpacket.MsgMhfGenerateUdGuildMap{AckHandle: 1})
		if ack := covBReadAck(t, s); ack.data[0] != 0xFF {
			t.Errorf("data = %x", ack.data)
		}
	})
	t.Run("applicant", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.hasAppResult = true
		repo.hasAppErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfGenerateUdGuildMap(s, &mhfpacket.MsgMhfGenerateUdGuildMap{AckHandle: 1})
		if ack := covBReadAck(t, s); ack.data[0] != 0xFF {
			t.Errorf("data = %x", ack.data)
		}
		if repo.savedInterceptionMaps != nil {
			t.Error("maps should not be saved for applicant")
		}
	})
	t.Run("save error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guild = &Guild{ID: 1}
		repo.saveInterceptionMapsErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfGenerateUdGuildMap(s, &mhfpacket.MsgMhfGenerateUdGuildMap{AckHandle: 1})
		if ack := covBReadAck(t, s); ack.code != 1 {
			t.Errorf("code = %d", ack.code)
		}
		var im InterceptionMaps
		if err := json.Unmarshal(repo.savedInterceptionMaps, &im); err != nil || len(im.Maps) != 5 {
			t.Errorf("saved maps invalid: err=%v maps=%d", err, len(im.Maps))
		}
	})
}

// ---------------------------------------------------------------------------
// Misc small handlers
// ---------------------------------------------------------------------------

func TestCovB_SetGuildManageRight_Error(t *testing.T) {
	server, repo := covBServer(cfg.ZZ)
	repo.setRecruiterErr = errCovB
	s := createMockSession(1, server)
	handleMsgMhfSetGuildManageRight(s, &mhfpacket.MsgMhfSetGuildManageRight{AckHandle: 1, CharID: 2, Allowed: true})
	if ack := covBReadAck(t, s); ack.code != 0 {
		t.Errorf("code = %d", ack.code)
	}
	if repo.recruiterSet == nil || !*repo.recruiterSet {
		t.Error("SetRecruiter not called with true")
	}
}

func TestCovB_AcquireMonthlyItem_Error(t *testing.T) {
	server, _ := covBServer(cfg.ZZ)
	stamp := &mockStampRepoForItems{}
	server.stampRepo = &covBStampRepo{mockStampRepoForItems: stamp}
	s := createMockSession(1, server)
	handleMsgMhfAcquireMonthlyItem(s, &mhfpacket.MsgMhfAcquireMonthlyItem{AckHandle: 1, Unk0: 1})
	if ack := covBReadAck(t, s); ack.code != 0 {
		t.Errorf("code = %d", ack.code)
	}
}

type covBStampRepo struct {
	*mockStampRepoForItems
}

func (m *covBStampRepo) SetMonthlyClaimed(_ uint32, _ string, _ time.Time) error { return errCovB }

func TestCovB_StubGuildHandlers(t *testing.T) {
	server, _ := covBServer(cfg.ZZ)
	s := createMockSession(1, server)
	handleMsgMhfUpdateForceGuildRank(s, nil)
	handleMsgMhfUpdateGuild(s, nil)
	handleMsgMhfUpdateGuildcard(s, nil)
	covBNoPacket(t, s)
}
