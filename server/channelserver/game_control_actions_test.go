package channelserver

import (
	"errors"
	"net"
	"testing"

	cfg "erupe-ce/config"
	"erupe-ce/server/gamecontrol"

	"go.uber.org/zap"
)

// testChannel builds a bare channel server for the session-action tests: no
// database, a mock net.Conn per session so kick/close are observable.
func testChannel(t *testing.T, sessions ...*Session) *Server {
	t.Helper()
	logger := zap.NewNop()
	c := &Server{
		logger:      logger,
		sessions:    map[net.Conn]*Session{},
		erupeConfig: &cfg.Config{SessionActions: cfg.SessionActionsOptions{Enabled: true}},
	}
	for _, s := range sessions {
		s.server = c
		if s.sendPackets == nil {
			s.sendPackets = make(chan packet, 20)
		}
		c.sessions[s.rawConn] = s
	}
	return c
}

func TestKickPlayerClosesTheSession(t *testing.T) {
	conn := NewMockNetConn()
	session := &Session{charID: 42, Name: "Hunter", rawConn: conn}
	c := testChannel(t, session)
	reg := NewLocalChannelRegistry([]*Server{c})

	if err := reg.KickPlayer(42, "afk"); err != nil {
		t.Fatalf("kick: %v", err)
	}
	conn.mu.Lock()
	closed := conn.closed
	conn.mu.Unlock()
	if !closed {
		t.Error("connection was not closed")
	}
}

func TestKickPlayerUnknownChar(t *testing.T) {
	c := testChannel(t)
	reg := NewLocalChannelRegistry([]*Server{c})
	if err := reg.KickPlayer(99, ""); !errors.Is(err, gamecontrol.ErrPlayerNotFound) {
		t.Errorf("err = %v, want ErrPlayerNotFound", err)
	}
}

func TestReloadStageUnknownStage(t *testing.T) {
	c := testChannel(t)
	reg := NewLocalChannelRegistry([]*Server{c})
	if _, err := reg.ReloadStage("hs_l0u1", 0); !errors.Is(err, gamecontrol.ErrStageNotFound) {
		t.Errorf("err = %v, want ErrStageNotFound", err)
	}
}

func TestResolveCourse(t *testing.T) {
	cases := []struct {
		in string
		id uint16
		ok bool
	}{
		{"NBoost", 12, true},
		{"nboost", 12, true}, // case-insensitive
		{"HL", 2, true},
		{"HunterLife", 2, true},
		{"  Rasta ", 8, true}, // trimmed
		{"12", 12, true},      // numeric slot
		{"nope", 0, false},
		{"99", 0, false}, // out of the 32 slots
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := resolveCourse(tc.in)
		if ok != tc.ok || (ok && got.ID != tc.id) {
			t.Errorf("resolveCourse(%q) = (%v, %v), want id %d ok %v", tc.in, got, ok, tc.id, tc.ok)
		}
	}
}

func TestCourseEnabledInConfig(t *testing.T) {
	c := &cfg.Config{Courses: []cfg.Course{
		{Name: "HunterLife", Enabled: true},
		{Name: "NBoost", Enabled: false},
	}}
	hl, _ := resolveCourse("HL")
	nb, _ := resolveCourse("NBoost")
	if !courseEnabledInConfig(c, hl) {
		t.Error("HL should be enabled")
	}
	if courseEnabledInConfig(c, nb) {
		t.Error("NBoost is configured but disabled")
	}
}

func TestSetKeyQuestValidation(t *testing.T) {
	session := &Session{charID: 42, Name: "Hunter", rawConn: NewMockNetConn()}
	c := testChannel(t, session)
	c.erupeConfig.RealClientMode = cfg.ZZ
	c.erupeConfig.SessionActions.AllowKeyQuest = true
	reg := NewLocalChannelRegistry([]*Server{c})

	if err := reg.SetKeyQuest(42, []byte{1, 2, 3}); !errors.Is(err, gamecontrol.ErrInvalidKQF) {
		t.Errorf("short kqf: err = %v, want ErrInvalidKQF", err)
	}
	kqf := make([]byte, 16)
	for i := range kqf {
		kqf[i] = byte(i)
	}
	if err := reg.SetKeyQuest(42, kqf); err != nil {
		t.Fatalf("set: %v", err)
	}
	if !session.kqfOverride || len(session.kqf) != 16 || session.kqf[15] != 15 {
		t.Errorf("override not applied: %v %v", session.kqfOverride, session.kqf)
	}

	// The caller's slice must not alias the session's.
	kqf[0] = 0xFF
	if session.kqf[0] == 0xFF {
		t.Error("kqf is aliased to the caller's buffer")
	}
}

func TestSetKeyQuestGates(t *testing.T) {
	session := &Session{charID: 42, Name: "Hunter", rawConn: NewMockNetConn()}
	c := testChannel(t, session)
	reg := NewLocalChannelRegistry([]*Server{c})
	kqf := make([]byte, 16)

	// Off by default.
	c.erupeConfig.RealClientMode = cfg.ZZ
	if err := reg.SetKeyQuest(42, kqf); !errors.Is(err, gamecontrol.ErrKeyQuestDisabled) {
		t.Errorf("disabled: err = %v, want ErrKeyQuestDisabled", err)
	}
	// Pre-G10 clients have no key quest in the save.
	c.erupeConfig.SessionActions.AllowKeyQuest = true
	c.erupeConfig.RealClientMode = cfg.G9
	if err := reg.SetKeyQuest(42, kqf); !errors.Is(err, gamecontrol.ErrKeyQuestUnsupported) {
		t.Errorf("old client: err = %v, want ErrKeyQuestUnsupported", err)
	}
	// Absent player.
	c.erupeConfig.RealClientMode = cfg.ZZ
	if err := reg.SetKeyQuest(99, kqf); !errors.Is(err, gamecontrol.ErrPlayerNotFound) {
		t.Errorf("absent: err = %v, want ErrPlayerNotFound", err)
	}
}

func TestTeleportGates(t *testing.T) {
	session := &Session{charID: 42, Name: "Hunter", rawConn: NewMockNetConn()}
	c := testChannel(t, session)
	reg := NewLocalChannelRegistry([]*Server{c})

	if err := reg.Teleport(42, "any"); !errors.Is(err, gamecontrol.ErrTeleportDisabled) {
		t.Errorf("disabled: err = %v, want ErrTeleportDisabled", err)
	}
	c.erupeConfig.SessionActions.AllowTeleport = true
	if err := reg.Teleport(42, "hs_l0u1"); !errors.Is(err, gamecontrol.ErrStageNotFound) {
		t.Errorf("unknown stage: err = %v, want ErrStageNotFound", err)
	}
	if err := reg.Teleport(99, "hs_l0u1"); !errors.Is(err, gamecontrol.ErrPlayerNotFound) {
		t.Errorf("absent: err = %v, want ErrPlayerNotFound", err)
	}
}

func TestFindStageByID(t *testing.T) {
	c := testChannel(t)
	stage := &Stage{id: "hs_l0u1", clients: map[*Session]uint32{}}
	c.stages.Store("hs_l0u1", stage)
	if got := c.findStageByID("hs_l0u1"); got != stage {
		t.Errorf("findStageByID = %v, want the stored stage", got)
	}
	if got := c.findStageByID("nope"); got != nil {
		t.Errorf("findStageByID(nope) = %v, want nil", got)
	}
}
