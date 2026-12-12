package channelserver

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"

	"github.com/jmoiron/sqlx"
)

// covAAckResult is a decoded MsgSysAck as queued on a session.
type covAAckResult struct {
	ackHandle uint32
	isBuffer  bool
	errorCode uint8
	payload   []byte
}

// covAReadAck pops the next queued packet from the session and decodes the
// MsgSysAck header (opcode(2) ack(4) isBuf(1) err(1) len(2) [len32(4)] data).
func covAReadAck(t *testing.T, s *Session) covAAckResult {
	t.Helper()
	select {
	case p := <-s.sendPackets:
		d := p.data
		if len(d) < 10 {
			t.Fatalf("ack too short: %d bytes", len(d))
		}
		r := covAAckResult{
			ackHandle: binary.BigEndian.Uint32(d[2:6]),
			isBuffer:  d[6] != 0,
			errorCode: d[7],
		}
		size := int(binary.BigEndian.Uint16(d[8:10]))
		off := 10
		if r.isBuffer && size == 0xFFFF {
			size = int(binary.BigEndian.Uint32(d[10:14]))
			off = 14
		}
		if !r.isBuffer {
			size = 4
		}
		if len(d) < off+size {
			t.Fatalf("ack payload truncated: have %d, want %d", len(d)-off, size)
		}
		r.payload = d[off : off+size]
		return r
	default:
		t.Fatal("no ack queued")
	}
	return covAAckResult{}
}

// covANoMorePackets asserts the session queue is empty.
func covANoMorePackets(t *testing.T, s *Session) {
	t.Helper()
	select {
	case <-s.sendPackets:
		t.Fatal("unexpected extra packet queued")
	default:
	}
}

// covAQuestServer builds a mock server whose BinPath is a fresh temp directory
// containing quests/ and scenarios/ subdirectories.
func covAQuestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"quests", "scenarios"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	server := createMockServer()
	server.erupeConfig.BinPath = dir
	server.erupeConfig.RealClientMode = cfg.ZZ
	server.questCache = NewQuestCache(60)
	return server, dir
}

func covAWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// covAEventQuestData returns a crafted quest body suitable for makeEventQuest
// (served through the quest cache) with the given length.
func covAEventQuestData(n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i)
	}
	return data
}

// covARecordingEventRepo records UpdateEventQuestStartTimes calls.
type covARecordingEventRepo struct {
	mockEventRepo
	updates   []EventQuestUpdate
	updateErr error
}

func (r *covARecordingEventRepo) UpdateEventQuestStartTimes(u []EventQuestUpdate) error {
	r.updates = append(r.updates, u...)
	return r.updateErr
}

// covABrokenDB returns a sqlx handle that fails every query (nothing listens
// on port 1), letting DB error branches run without a real database.
func covABrokenDB(t *testing.T) *sqlx.DB {
	t.Helper()
	db, err := sqlx.Open("postgres", "host=127.0.0.1 port=1 user=x password=x dbname=x sslmode=disable connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// --- loadQuestFile ---------------------------------------------------------

func TestCovA_LoadQuestFile_JSONCompiledAndCached(t *testing.T) {
	server, dir := covAQuestServer(t)
	s := createMockSession(1, server)
	path := filepath.Join(dir, "quests", "00001d0.json")
	covAWriteFile(t, path, []byte(minimalQuestJSON))

	got := loadQuestFile(s, 1)
	if got == nil {
		t.Fatal("loadQuestFile returned nil for a valid JSON quest")
	}
	if len(got) <= questBodyLenZZ {
		t.Fatalf("result length %d should exceed body length %d", len(got), questBodyLenZZ)
	}
	// The master string pointer is rewritten to point right after the body.
	if ptr := binary.LittleEndian.Uint32(got[questStringPointerOff:]); ptr != questBodyLenZZ {
		t.Errorf("string pointer = %d, want %d", ptr, questBodyLenZZ)
	}
	// First string pointer follows the body plus padding.
	if p0 := binary.LittleEndian.Uint32(got[questBodyLenZZ:]); p0 != questBodyLenZZ+questStringTablePadding {
		t.Errorf("first string pointer = %d, want %d", p0, questBodyLenZZ+questStringTablePadding)
	}

	// Second call is served from the cache even if the file disappears.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	again := loadQuestFile(s, 1)
	if !bytes.Equal(got, again) {
		t.Error("cached result differs from first load")
	}
}

func TestCovA_LoadQuestFile_MissingAndInvalid(t *testing.T) {
	server, dir := covAQuestServer(t)
	s := createMockSession(1, server)
	if got := loadQuestFile(s, 2); got != nil {
		t.Errorf("missing quest: got %d bytes, want nil", len(got))
	}
	covAWriteFile(t, filepath.Join(dir, "quests", "00003d0.json"), []byte("{not json"))
	if got := loadQuestFile(s, 3); got != nil {
		t.Errorf("invalid JSON quest: got %d bytes, want nil", len(got))
	}
}

func TestCovA_LoadQuestFile_BinPerClientMode(t *testing.T) {
	compiled, err := CompileQuestJSON([]byte(minimalQuestJSON), "")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	cases := []struct {
		mode     cfg.Mode
		backport bool
		bodyLen  int
	}{
		{cfg.ZZ, false, questBodyLenZZ},
		{cfg.Z1, false, questBodyLenZ1},
		{cfg.G101, false, questBodyLenG101},
		{cfg.F5, false, questBodyLenF5},
		{cfg.S6, false, questBodyLenS6},
		{cfg.Z1, true, questBodyLenZ1},
		{cfg.G91, true, questBodyLenG101},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("mode%d_backport=%v", int(tc.mode), tc.backport), func(t *testing.T) {
			server, dir := covAQuestServer(t)
			server.erupeConfig.RealClientMode = tc.mode
			server.erupeConfig.DebugOptions.AutoQuestBackport = tc.backport
			s := createMockSession(1, server)
			covAWriteFile(t, filepath.Join(dir, "quests", "00010d0.bin"), append([]byte(nil), compiled...))

			got := loadQuestFile(s, 10)
			if got == nil {
				t.Fatal("loadQuestFile returned nil")
			}
			if ptr := binary.LittleEndian.Uint32(got[questStringPointerOff:]); int(ptr) != tc.bodyLen {
				t.Errorf("string pointer = %d, want body length %d", ptr, tc.bodyLen)
			}
			if len(got) < tc.bodyLen+questStringCount*4 {
				t.Errorf("result too short: %d", len(got))
			}
		})
	}
}

// --- makeEventQuest --------------------------------------------------------

func TestCovA_MakeEventQuest_MaxPlayersByType(t *testing.T) {
	server, _ := covAQuestServer(t)
	gp := &server.erupeConfig.GameplayOptions
	gp.RegularRavienteMaxPlayers = 11
	gp.ViolentRavienteMaxPlayers = 12
	gp.BerserkRavienteMaxPlayers = 13
	gp.ExtremeRavienteMaxPlayers = 14
	gp.SmallBerserkRavienteMaxPlayers = 15
	s := createMockSession(1, server)
	data := covAEventQuestData(400)
	server.questCache.Put(500, "", data)

	cases := []struct {
		questType uint8
		want      uint8
	}{
		{QuestTypeRegularRaviente, 11},
		{QuestTypeViolentRaviente, 12},
		{QuestTypeBerserkRaviente, 13},
		{QuestTypeExtremeRaviente, 14},
		{QuestTypeSmallBerserkRavi, 15},
		{1, 4},
	}
	for _, tc := range cases {
		out, err := makeEventQuest(s, EventQuest{ID: 77, QuestID: 500, QuestType: tc.questType, MaxPlayers: 4, Mark: 0xAABBCCDD, Flags: -1})
		if err != nil {
			t.Fatalf("type %d: %v", tc.questType, err)
		}
		if id := binary.BigEndian.Uint32(out[0:4]); id != 77 {
			t.Errorf("type %d: id = %d", tc.questType, id)
		}
		if out[9] != tc.want {
			t.Errorf("type %d: max players = %d, want %d", tc.questType, out[9], tc.want)
		}
		if out[10] != tc.questType {
			t.Errorf("quest type byte = %d, want %d", out[10], tc.questType)
		}
		if out[11] != 1 {
			t.Errorf("type %d: available flag = %d, want 1", tc.questType, out[11])
		}
		if mark := binary.BigEndian.Uint32(out[14:18]); mark != 0xAABBCCDD {
			t.Errorf("mark = %#x", mark)
		}
		if l := binary.BigEndian.Uint16(out[20:22]); int(l) != len(data) {
			t.Errorf("data length = %d, want %d", l, len(data))
		}
		// Trailing empty pascal string: len byte 1 + NUL.
		if !bytes.Equal(out[len(out)-2:], []byte{1, 0}) {
			t.Errorf("trailer = % x", out[len(out)-2:])
		}
	}
}

func TestCovA_MakeEventQuest_FlagsAndVariant(t *testing.T) {
	const tf = questFrameTimeFlagOffset
	const v3 = questFrameVariant3Offset
	cases := []struct {
		name         string
		mode         cfg.Mode
		season       bool
		flags        int
		questType    uint8
		wantTimeFlag func(orig byte) byte
		wantV3       func(orig byte) byte
	}{
		{"file flags kept", cfg.ZZ, false, -1, 1, func(o byte) byte { return o }, func(o byte) byte { return o &^ 0x20 }},
		{"db flags override", cfg.ZZ, false, 0x12, 1, func(byte) byte { return 0x12 }, func(o byte) byte { return o &^ 0x20 }},
		{"season override masks", cfg.ZZ, true, 0x12, 1, func(o byte) byte { return o & 0xE0 }, func(o byte) byte { return o &^ 0x20 }},
		{"diva keeps interception", cfg.ZZ, false, -1, QuestTypeDivaDefenseB, func(o byte) byte { return o }, func(o byte) byte { return o }},
		{"pre-G2 no mark", cfg.G1, false, -1, 1, func(o byte) byte { return o }, func(o byte) byte { return o &^ 0x20 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := covAQuestServer(t)
			server.erupeConfig.RealClientMode = tc.mode
			server.erupeConfig.GameplayOptions.SeasonOverride = tc.season
			s := createMockSession(1, server)
			data := covAEventQuestData(400)
			// Ensure both bitfields carry all bits.
			hdr := 22
			if tc.mode < cfg.G2 {
				hdr = 18
			}
			data[tf-hdr] = 0xFF
			data[v3-hdr] = 0xFF
			server.questCache.Put(600, "", append([]byte(nil), data...))

			out, err := makeEventQuest(s, EventQuest{ID: 1, QuestID: 600, QuestType: tc.questType, Flags: tc.flags})
			if err != nil {
				t.Fatal(err)
			}
			if want := hdr + len(data) + 2; len(out) != want {
				t.Fatalf("len = %d, want %d", len(out), want)
			}
			if got, want := out[tf], tc.wantTimeFlag(0xFF); got != want {
				t.Errorf("time flag = %#x, want %#x", got, want)
			}
			if got, want := out[v3], tc.wantV3(0xFF); got != want {
				t.Errorf("variant3 = %#x, want %#x", got, want)
			}
		})
	}
}

func TestCovA_MakeEventQuest_MissingFile(t *testing.T) {
	server, _ := covAQuestServer(t)
	s := createMockSession(1, server)
	if _, err := makeEventQuest(s, EventQuest{QuestID: 4242}); err == nil {
		t.Fatal("expected error for missing quest file")
	}
}

func TestCovA_MakeEventQuest_SpecialToolDBError(t *testing.T) {
	server, _ := covAQuestServer(t)
	server.db = covABrokenDB(t)
	s := createMockSession(1, server)
	server.questCache.Put(700, "", covAEventQuestData(400))
	out, err := makeEventQuest(s, EventQuest{ID: 1, QuestID: 700, QuestType: QuestTypeSpecialTool, MaxPlayers: 4, Flags: -1})
	if err != nil {
		t.Fatal(err)
	}
	if out[11] != 0 {
		t.Errorf("special tool quest with DB error must be locked, got %d", out[11])
	}
}

func TestCovA_MakeEventQuest_SpecialToolDB(t *testing.T) {
	db := SetupTestDB(t)
	server, _ := covAQuestServer(t)
	SetTestDB(server, db)
	userID := CreateTestUser(t, db, "covA_quest_user")
	charID := CreateTestCharacter(t, db, userID, "CovAQuest")
	s := createMockSession(charID, server)
	server.questCache.Put(23000, "", covAEventQuestData(400))
	server.questCache.Put(23001, "", covAEventQuestData(400))

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	future := time.Now().Add(48 * time.Hour)
	past := time.Now().Add(-48 * time.Hour)
	mustExec(`INSERT INTO campaigns (id, stamps, end_time, reward_type) VALUES (901, 2, $1, 2), (902, 0, $2, 2)`, future, past)
	mustExec(`INSERT INTO campaign_rewards (campaign_id, item_type, quantity, item_id) VALUES (901, 9, 1, 23000), (902, 9, 1, 23001)`)

	eq := EventQuest{ID: 1, QuestID: 23000, QuestType: QuestTypeSpecialTool, Flags: -1}
	out, err := makeEventQuest(s, eq)
	if err != nil {
		t.Fatal(err)
	}
	if out[11] != 0 {
		t.Errorf("no stamps: unlocked = %d, want 0", out[11])
	}

	mustExec(`INSERT INTO campaign_state (campaign_id, character_id, code) VALUES (901, $1, 'A'), (901, $1, 'B')`, charID)
	out, _ = makeEventQuest(s, eq)
	if out[11] != 1 {
		t.Errorf("enough stamps before deadline: unlocked = %d, want 1", out[11])
	}

	// Campaign 902 has expired; even one stamp (minimum required) is not enough.
	mustExec(`INSERT INTO campaign_state (campaign_id, character_id, code) VALUES (902, $1, 'C')`, charID)
	out, _ = makeEventQuest(s, EventQuest{ID: 2, QuestID: 23001, QuestType: QuestTypeSpecialTool, Flags: -1})
	if out[11] != 0 {
		t.Errorf("expired campaign: unlocked = %d, want 0", out[11])
	}
}

// --- handleMsgMhfEnumerateQuest -------------------------------------------

type covAEnumQuestResult struct {
	returned  uint16
	quests    []byte
	tuneIDs   map[uint16]uint16
	tuneCount int
	total     uint16
	next      uint16
}

func covAParseEnumerateQuest(t *testing.T, payload []byte, questBytes int) covAEnumQuestResult {
	t.Helper()
	r := covAEnumQuestResult{tuneIDs: map[uint16]uint16{}}
	r.returned = binary.BigEndian.Uint16(payload[0:2])
	r.quests = payload[2 : 2+questBytes]
	p := payload[2+questBytes:]
	offset := binary.BigEndian.Uint16(p[0:2])
	r.tuneCount = int(binary.BigEndian.Uint16(p[2:4]))
	p = p[4:]
	for i := 0; i < r.tuneCount; i++ {
		e := p[i*10 : i*10+10]
		if binary.BigEndian.Uint16(e[2:4]) != offset {
			t.Fatalf("tune entry %d: offset echo mismatch", i)
		}
		r.tuneIDs[binary.BigEndian.Uint16(e[0:2])^offset] = binary.BigEndian.Uint16(e[8:10]) ^ offset
	}
	p = p[r.tuneCount*10:]
	nItems := int(binary.BigEndian.Uint16(p[0:2]))
	nBets := int(binary.BigEndian.Uint16(p[4:6]))
	if nItems != 19 || nBets != 4 {
		t.Fatalf("vs quest items/bets = %d/%d, want 19/4", nItems, nBets)
	}
	p = p[8+nItems*2+nBets*8:]
	if len(p) != 4 {
		t.Fatalf("trailer length = %d, want 4", len(p))
	}
	r.total = binary.BigEndian.Uint16(p[0:2])
	r.next = binary.BigEndian.Uint16(p[2:4])
	return r
}

func TestCovA_EnumerateQuest_QuestsAndCycling(t *testing.T) {
	server, _ := covAQuestServer(t)
	data := covAEventQuestData(400)
	server.questCache.Put(100, "", data)
	server.questCache.Put(101, "", covAEventQuestData(100)) // too short → skipped
	now := time.Now()
	repo := &covARecordingEventRepo{}
	repo.eventQuests = []EventQuest{
		{ID: 1, QuestID: 100, QuestType: 1, MaxPlayers: 4, Flags: -1},
		{ID: 2, QuestID: 101, QuestType: 1, Flags: -1},
		{ID: 3, QuestID: 9999, QuestType: 1, Flags: -1}, // missing file → skipped
		// Started long ago with a 1 day active / 1 day inactive cycle: rotated.
		{ID: 4, QuestID: 100, QuestType: 1, Flags: -1, StartTime: now.Add(-30*24*time.Hour - time.Hour), ActiveDays: 1, InactiveDays: 1},
		// Starts in the future: inactive → skipped, no rotation.
		{ID: 5, QuestID: 100, QuestType: 1, Flags: -1, StartTime: now.Add(72 * time.Hour), ActiveDays: 1, InactiveDays: 1},
	}
	server.eventRepo = repo
	s := createMockSession(1, server)

	handleMsgMhfEnumerateQuest(s, &mhfpacket.MsgMhfEnumerateQuest{AckHandle: 9})
	ack := covAReadAck(t, s)
	if ack.errorCode != 0 || ack.ackHandle != 9 {
		t.Fatalf("ack err=%d handle=%d", ack.errorCode, ack.ackHandle)
	}

	one, _ := makeEventQuest(s, repo.eventQuests[0])
	// Quest 4 may or may not be inside its active window after rotation,
	// depending on the 12:00 JST normalisation; derive the count from the
	// returned field.
	returned := int(binary.BigEndian.Uint16(ack.payload[0:2]))
	if returned < 1 || returned > 2 {
		t.Fatalf("returned = %d, want 1 or 2", returned)
	}
	r := covAParseEnumerateQuest(t, ack.payload, returned*len(one))
	if !bytes.Equal(r.quests[:len(one)], one) {
		t.Error("first quest blob differs from makeEventQuest output")
	}
	if int(r.total) != returned || int(r.next) != returned {
		t.Errorf("total/next = %d/%d, want %d", r.total, r.next, returned)
	}
	if len(repo.updates) != 1 || repo.updates[0].ID != 4 {
		t.Fatalf("updates = %+v, want one rotation for quest 4", repo.updates)
	}
	if st := repo.updates[0].StartTime; st.Hour() != 12 || st.Minute() != 0 || !st.After(now.Add(-3*24*time.Hour)) {
		t.Errorf("rotated start time = %v, want recent 12:00", st)
	}
	if r.tuneCount != tuneLimitZZ && r.tuneCount > tuneLimitZZ {
		t.Errorf("tune count %d exceeds limit", r.tuneCount)
	}
}

func TestCovA_EnumerateQuest_OffsetSkipsAlreadySent(t *testing.T) {
	server, _ := covAQuestServer(t)
	server.questCache.Put(100, "", covAEventQuestData(400))
	server.eventRepo = &mockEventRepo{eventQuests: []EventQuest{
		{ID: 1, QuestID: 100, Flags: -1},
		{ID: 2, QuestID: 100, Flags: -1},
		{ID: 3, QuestID: 100, Flags: -1},
	}}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateQuest(s, &mhfpacket.MsgMhfEnumerateQuest{AckHandle: 1, Offset: 2})
	ack := covAReadAck(t, s)
	one, _ := makeEventQuest(s, EventQuest{ID: 3, QuestID: 100, Flags: -1})
	r := covAParseEnumerateQuest(t, ack.payload, len(one))
	if r.returned != 1 || r.total != 3 || r.next != 3 {
		t.Errorf("returned/total/next = %d/%d/%d, want 1/3/3", r.returned, r.total, r.next)
	}
	if !bytes.Equal(r.quests, one) {
		t.Error("returned quest should be the third one")
	}
}

func TestCovA_EnumerateQuest_RepoErrorAndTuneValues(t *testing.T) {
	server, _ := covAQuestServer(t)
	gp := &server.erupeConfig.GameplayOptions
	gp.DisableHunterNavi = true
	gp.EnableKaijiEvent = true
	gp.EnableHiganjimaEvent = true
	gp.EnableNierEvent = true
	gp.DisableRoad = true
	gp.GCPMultiplier = 0.2
	gp.HRPMultiplier = 1.5
	gp.ExtraCarves = 3
	repo := &covARecordingEventRepo{updateErr: errors.New("boom")}
	repo.eventQuestErr = errors.New("db down")
	server.eventRepo = repo
	s := createMockSession(1, server)

	handleMsgMhfEnumerateQuest(s, &mhfpacket.MsgMhfEnumerateQuest{AckHandle: 1})
	r := covAParseEnumerateQuest(t, covAReadAck(t, s).payload, 0)
	if r.returned != 0 || r.total != 0 {
		t.Errorf("returned/total = %d/%d, want 0/0", r.returned, r.total)
	}
	if len(repo.updates) != 0 {
		t.Error("UpdateEventQuestStartTimes must not run when GetEventQuests fails")
	}
	want := map[uint16]uint16{
		1037: 1, 1106: 1, 1144: 1, 1153: 1, 1155: 1,
		1020: 20, 3000: 150, 3012: 150, 3208: 3, 1001: 100,
	}
	for id, v := range want {
		got, ok := r.tuneIDs[id]
		if !ok {
			t.Errorf("tune id %d missing", id)
		} else if got != v {
			t.Errorf("tune id %d = %d, want %d", id, got, v)
		}
	}
}

func TestCovA_EnumerateQuest_TuneLimitPerMode(t *testing.T) {
	cases := []struct {
		mode  cfg.Mode
		limit int
	}{
		{cfg.G1, tuneLimitG1},
		{cfg.G3, tuneLimitG3},
		{cfg.GG, tuneLimitGG},
		{cfg.G61, tuneLimitG61},
		{cfg.G7, tuneLimitG7},
		{cfg.G81, tuneLimitG81},
		{cfg.G91, tuneLimitG91},
		{cfg.G101, tuneLimitG101},
		{cfg.Z2, tuneLimitZ2},
		{cfg.ZZ, tuneLimitZZ},
	}
	var full int
	for _, tc := range cases {
		server, _ := covAQuestServer(t)
		server.erupeConfig.RealClientMode = tc.mode
		server.eventRepo = &mockEventRepo{}
		s := createMockSession(1, server)
		handleMsgMhfEnumerateQuest(s, &mhfpacket.MsgMhfEnumerateQuest{AckHandle: 1})
		r := covAParseEnumerateQuest(t, covAReadAck(t, s).payload, 0)
		if tc.mode == cfg.ZZ {
			full = r.tuneCount
		}
		if r.tuneCount > tc.limit {
			t.Errorf("mode %v: tune count %d > limit %d", tc.mode, r.tuneCount, tc.limit)
		}
		if tc.mode == cfg.G1 && r.tuneCount != tuneLimitG1 {
			t.Errorf("G1 should be truncated to %d, got %d", tuneLimitG1, r.tuneCount)
		}
	}
	if full == 0 {
		t.Error("ZZ tune list empty")
	}
}

func TestCovA_TuneHelpers(t *testing.T) {
	if v := multiplierToTuneValue(0.20); v != 20 {
		t.Errorf("multiplierToTuneValue(0.20) = %d, want 20", v)
	}
	if v := multiplierToTuneValue(2.5); v != 250 {
		t.Errorf("multiplierToTuneValue(2.5) = %d, want 250", v)
	}
	r := getTuneValueRange(3000, 7)
	if len(r) != 13 {
		t.Fatalf("range len = %d, want 13", len(r))
	}
	for i, tv := range r {
		if tv.ID != 3000+uint16(i) || tv.Value != 7 {
			t.Errorf("entry %d = %+v", i, tv)
		}
	}
}

func TestCovA_GetUdBonusQuestInfo_Empty(t *testing.T) {
	server := createMockServer()
	s := createMockSession(1, server)
	handleMsgMhfGetUdBonusQuestInfo(s, &mhfpacket.MsgMhfGetUdBonusQuestInfo{AckHandle: 3})
	ack := covAReadAck(t, s)
	if ack.errorCode != 0 || !bytes.Equal(ack.payload, []byte{0}) {
		t.Errorf("payload = % x err=%d, want single zero count", ack.payload, ack.errorCode)
	}
}

// --- seasonConversion / questFileExists -----------------------------------

func TestCovA_SeasonConversion(t *testing.T) {
	timeLetter, opposite := "n", "d"
	if TimeGameAbsolute() > 2880 {
		timeLetter, opposite = "d", "n"
	}
	cases := []struct {
		name  string
		files func(season uint8) []string
		want  func(season uint8) string
	}{
		{"seasonal variant", func(se uint8) []string { return []string{fmt.Sprintf("00042d%d.bin", se)} },
			func(se uint8) string { return fmt.Sprintf("00042d%d", se) }},
		{"original as-is", func(se uint8) []string { return []string{fmt.Sprintf("00042d%d.json", (se+1)%3)} },
			func(se uint8) string { return fmt.Sprintf("00042d%d", (se+1)%3) }},
		{"current time base", func(uint8) []string { return []string{"00042" + timeLetter + "0.bin"} },
			func(uint8) string { return "00042" + timeLetter + "0" }},
		{"opposite time base", func(uint8) []string { return []string{"00042" + opposite + "0.json"} },
			func(uint8) string { return "00042" + opposite + "0" }},
		{"nothing found", func(uint8) []string { return nil },
			func(se uint8) string { return fmt.Sprintf("00042d%d", (se+1)%3) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, dir := covAQuestServer(t)
			s := createMockSession(1, server)
			season := server.Season()
			for _, f := range tc.files(season) {
				covAWriteFile(t, filepath.Join(dir, "quests", f), []byte("x"))
			}
			// Request a non-current season so the first lookup only hits when
			// the seasonal file exists.
			req := fmt.Sprintf("00042d%d", (season+1)%3)
			switch tc.name {
			case "current time base", "opposite time base":
				// Make sure "original as-is" cannot match either.
				req = fmt.Sprintf("00042x%d", (season+1)%3)
			}
			got := seasonConversion(s, req)
			want := tc.want(season)
			if tc.name == "nothing found" {
				want = req
			}
			if got != want {
				t.Errorf("seasonConversion(%q) = %q, want %q", req, got, want)
			}
		})
	}
}

// --- handleMsgSysGetFile ---------------------------------------------------

func TestCovA_GetFile_QuestVariants(t *testing.T) {
	server, dir := covAQuestServer(t)
	server.erupeConfig.DebugOptions.QuestTools = true
	s := createMockSession(1, server)

	covAWriteFile(t, filepath.Join(dir, "quests", "q_json.json"), []byte(minimalQuestJSON))
	covAWriteFile(t, filepath.Join(dir, "quests", "q_bad.json"), []byte("{"))
	if err := os.Mkdir(filepath.Join(dir, "quests", "q_dir.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	want, err := CompileQuestJSON([]byte(minimalQuestJSON), "")
	if err != nil {
		t.Fatal(err)
	}

	handleMsgSysGetFile(s, &mhfpacket.MsgSysGetFile{AckHandle: 1, Filename: "q_json"})
	if ack := covAReadAck(t, s); ack.errorCode != 0 || !bytes.Equal(ack.payload, want) {
		t.Errorf("json quest: err=%d, payload match=%v", ack.errorCode, bytes.Equal(ack.payload, want))
	}
	for _, name := range []string{"q_bad", "q_dir", "q_missing"} {
		handleMsgSysGetFile(s, &mhfpacket.MsgSysGetFile{AckHandle: 2, Filename: name})
		if ack := covAReadAck(t, s); ack.errorCode != 1 {
			t.Errorf("%s: expected fail ack, got err=%d", name, ack.errorCode)
		}
	}
	covANoMorePackets(t, s)
}

func TestCovA_GetFile_SeasonOverrideAndBackport(t *testing.T) {
	server, dir := covAQuestServer(t)
	server.erupeConfig.GameplayOptions.SeasonOverride = true
	server.erupeConfig.RealClientMode = cfg.Z1
	server.erupeConfig.DebugOptions.AutoQuestBackport = true
	s := createMockSession(1, server)
	compiled, err := CompileQuestJSON([]byte(minimalQuestJSON), "")
	if err != nil {
		t.Fatal(err)
	}
	seasonal := fmt.Sprintf("00077d%d", server.Season())
	covAWriteFile(t, filepath.Join(dir, "quests", seasonal+".bin"), compiled)

	handleMsgSysGetFile(s, &mhfpacket.MsgSysGetFile{AckHandle: 1, Filename: fmt.Sprintf("00077d%d", (server.Season()+1)%3)})
	ack := covAReadAck(t, s)
	if ack.errorCode != 0 {
		t.Fatalf("expected success, got err=%d", ack.errorCode)
	}
	wantData := BackportQuest(append([]byte(nil), compiled...), cfg.Z1)
	if !bytes.Equal(ack.payload, wantData) {
		t.Error("payload should be the backported seasonal quest")
	}
}

func TestCovA_GetFile_Scenario(t *testing.T) {
	server, dir := covAQuestServer(t)
	server.erupeConfig.DebugOptions.QuestTools = true
	s := createMockSession(1, server)

	newPkt := func(main uint32) *mhfpacket.MsgSysGetFile {
		p := &mhfpacket.MsgSysGetFile{AckHandle: 5, IsScenario: true}
		p.ScenarioIdentifer.CategoryID = 3
		p.ScenarioIdentifer.MainID = main
		p.ScenarioIdentifer.ChapterID = 1
		p.ScenarioIdentifer.Flags = 2
		return p
	}
	name := func(main uint32) string { return fmt.Sprintf("3_0_0_0_S%d_T2_C1", main) }
	scDir := filepath.Join(dir, "scenarios")
	covAWriteFile(t, filepath.Join(scDir, name(1)+".bin"), []byte{0xDE, 0xAD})
	covAWriteFile(t, filepath.Join(scDir, name(2)+".json"), []byte("{}"))
	covAWriteFile(t, filepath.Join(scDir, name(3)+".json"), []byte("{"))
	if err := os.Mkdir(filepath.Join(scDir, name(4)+".json"), 0o755); err != nil {
		t.Fatal(err)
	}
	wantJSON, err := CompileScenarioJSON([]byte("{}"), "")
	if err != nil {
		t.Fatal(err)
	}

	handleMsgSysGetFile(s, newPkt(1))
	if ack := covAReadAck(t, s); ack.errorCode != 0 || !bytes.Equal(ack.payload, []byte{0xDE, 0xAD}) {
		t.Errorf("bin scenario: err=%d payload=% x", ack.errorCode, ack.payload)
	}
	handleMsgSysGetFile(s, newPkt(2))
	if ack := covAReadAck(t, s); ack.errorCode != 0 || !bytes.Equal(ack.payload, wantJSON) {
		t.Errorf("json scenario: err=%d payload=% x", ack.errorCode, ack.payload)
	}
	for _, main := range []uint32{3, 4, 5} {
		handleMsgSysGetFile(s, newPkt(main))
		if ack := covAReadAck(t, s); ack.errorCode != 1 {
			t.Errorf("scenario %d: expected fail ack, got err=%d", main, ack.errorCode)
		}
	}
}

func TestCovA_LoadBinary_ErrorKinds(t *testing.T) {
	server, dir := covAQuestServer(t)
	s := createMockSession(1, server)
	if _, err := loadQuestBinary(s, "nope"); !errors.Is(err, errFileNotFound) {
		t.Errorf("missing quest: err = %v, want errFileNotFound", err)
	}
	if _, err := loadScenarioBinary(s, "nope"); !errors.Is(err, errFileNotFound) {
		t.Errorf("missing scenario: err = %v, want errFileNotFound", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "quests", "d.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := loadQuestBinary(s, "d"); err == nil || errors.Is(err, errFileNotFound) {
		t.Errorf("directory quest: err = %v, want non-not-found error", err)
	}
}
