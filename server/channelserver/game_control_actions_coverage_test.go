package channelserver

import (
	"errors"
	"net"
	"testing"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/mhfcourse"
	cfg "erupe-ce/config"
	"erupe-ce/network"
	"erupe-ce/server/gamecontrol"
)

// covCRightsRepo is a user repo whose rights can be read, written and failed.
type covCRightsRepo struct {
	*mockUserRepoForItems
	rights   uint32
	getErr   error
	setErr   error
	setCalls int
}

func (m *covCRightsRepo) GetRights(_ uint32) (uint32, error) { return m.rights, m.getErr }
func (m *covCRightsRepo) SetRights(_ uint32, r uint32) error {
	m.setCalls++
	if m.setErr != nil {
		return m.setErr
	}
	m.rights = r
	return nil
}

// covCChannel builds a mock channel with sessions registered by fake conns.
func covCChannel(port uint16, sessions ...*Session) *Server {
	c := createMockServer()
	c.Port = port
	for _, s := range sessions {
		s.server = c
		c.sessions[&mockConn{}] = s
	}
	return c
}

func covCDrainOpcodes(s *Session) []uint16 {
	var ops []uint16
	for {
		select {
		case p := <-s.sendPackets:
			if len(p.data) >= 2 {
				ops = append(ops, uint16(p.data[0])<<8|uint16(p.data[1]))
			}
		default:
			return ops
		}
	}
}

func TestCovC_ReloadStage_ReloadsOccupants(t *testing.T) {
	a := createMockSession(1, nil)
	b := createMockSession(2, nil)
	outsider := createMockSession(3, nil)
	c := covCChannel(54001, a, b, outsider)
	stage := NewStage("sl1Ns200p0a0u0")
	stage.objects[10] = &Object{id: 10, ownerCharID: 2, x: 1, y: 2, z: 3}
	stage.objects[11] = &Object{id: 11, ownerCharID: 1}
	c.stages.Store(stage.id, stage)
	a.stage, b.stage = stage, stage
	other := createMockServer()
	other.Port = 54002
	reg := NewLocalChannelRegistry([]*Server{other, c})

	n, err := reg.ReloadStage(stage.id, 54001)
	if err != nil || n != 2 {
		t.Fatalf("ReloadStage = %d, %v; want 2, nil", n, err)
	}
	if outsider.stage != nil || len(outsider.sendPackets) != 0 {
		t.Error("session outside the stage must not be reloaded")
	}
	// Each occupant gets a chat message, a delete burst and a reload burst.
	ops := covCDrainOpcodes(a)
	if len(ops) != 3 {
		t.Fatalf("session a got %d packets, want 3", len(ops))
	}
	if ops[1] != uint16(network.MSG_SYS_DELETE_OBJECT) {
		t.Errorf("delete burst starts with %#x", ops[1])
	}
	if ops[2] != uint16(network.MSG_SYS_INSERT_USER) {
		t.Errorf("reload burst starts with %#x", ops[2])
	}
}

func TestCovC_ReloadStage_EmptyStageAndPortFilter(t *testing.T) {
	c := covCChannel(54001)
	c.stages.Store("empty", NewStage("empty"))
	reg := NewLocalChannelRegistry([]*Server{c})
	if n, err := reg.ReloadStage("empty", 0); n != 0 || err != nil {
		t.Errorf("empty stage: %d, %v", n, err)
	}
	if _, err := reg.ReloadStage("empty", 1); !errors.Is(err, gamecontrol.ErrStageNotFound) {
		t.Errorf("other port: err = %v, want ErrStageNotFound", err)
	}
}

func TestCovC_ReloadStageFor_NoStage(t *testing.T) {
	s := createMockSession(1, createMockServer())
	reloadStageFor(s)
	if len(s.sendPackets) != 0 {
		t.Error("no packets expected without a stage")
	}
}

func TestCovC_SetCourse_Offline(t *testing.T) {
	c := covCChannel(54001)
	repo := &covCRightsRepo{mockUserRepoForItems: &mockUserRepoForItems{}, rights: 1}
	c.userRepo = repo
	reg := NewLocalChannelRegistry([]*Server{createMockServer(), c})

	hl, _ := resolveCourse("HL")
	got, err := reg.SetCourse(9, "HL", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Course != hl.Aliases()[0] || !got.Enabled || got.RightsBefore != 1 || got.RightsAfter != 1|hl.Value() {
		t.Errorf("change = %+v", got)
	}
	if repo.rights != 1|hl.Value() {
		t.Errorf("stored rights = %d", repo.rights)
	}

	// Enabling again is a no-op write.
	if _, err := reg.SetCourse(9, "HL", true); err != nil || repo.setCalls != 1 {
		t.Errorf("idempotent enable: err=%v setCalls=%d", err, repo.setCalls)
	}

	got, err = reg.SetCourse(9, "hl", false)
	if err != nil || got.RightsAfter != 1 || repo.rights != 1 {
		t.Errorf("disable: %+v %v rights=%d", got, err, repo.rights)
	}
}

func TestCovC_SetCourse_Errors(t *testing.T) {
	if _, err := NewLocalChannelRegistry([]*Server{covCChannel(1)}).SetCourse(1, "nope", true); !errors.Is(err, gamecontrol.ErrUnknownCourse) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := NewLocalChannelRegistry([]*Server{covCChannel(1)}).SetCourse(1, "HL", true); err == nil {
		t.Error("expected error without a user repository")
	}

	c := covCChannel(1)
	c.userRepo = &covCRightsRepo{mockUserRepoForItems: &mockUserRepoForItems{}, getErr: errNotFound}
	if _, err := NewLocalChannelRegistry([]*Server{c}).SetCourse(1, "HL", true); !errors.Is(err, errNotFound) {
		t.Errorf("read error: %v", err)
	}

	c.userRepo = &covCRightsRepo{mockUserRepoForItems: &mockUserRepoForItems{}, setErr: errNotFound}
	if _, err := NewLocalChannelRegistry([]*Server{c}).SetCourse(1, "HL", true); !errors.Is(err, errNotFound) {
		t.Errorf("write error: %v", err)
	}
}

func TestCovC_SetCourse_LiveSession(t *testing.T) {
	live := createMockSession(5, nil)
	live.userID = 77
	c := covCChannel(54001, live)
	repo := &covCRightsRepo{mockUserRepoForItems: &mockUserRepoForItems{}}
	c.userRepo = repo
	reg := NewLocalChannelRegistry([]*Server{c})

	// Not enabled server-wide: refused before any write.
	if _, err := reg.SetCourse(77, "NBoost", true); !errors.Is(err, gamecontrol.ErrCourseDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	if repo.setCalls != 0 {
		t.Error("disabled course must not be written")
	}

	// A numeric slot without an alias cannot be enabled in the config: it is
	// refused instead of panicking on the missing alias.
	if _, err := reg.SetCourse(77, "13", true); !errors.Is(err, gamecontrol.ErrCourseDisabled) {
		t.Fatalf("alias-less slot: %v", err)
	}

	c.erupeConfig.Courses = []cfg.Course{{Name: "NBoost", Enabled: true}}
	got, err := reg.SetCourse(77, "NBoost", true)
	if err != nil {
		t.Fatal(err)
	}
	boost := mhfcourse.Course{ID: 12}
	if got.RightsAfter != boost.Value() {
		t.Errorf("rights after = %d", got.RightsAfter)
	}
	// The live session is pushed a rights update.
	select {
	case p := <-live.sendPackets:
		op := byteframe.NewByteFrameFromBytes(p.data).ReadUint16()
		if op != uint16(network.MSG_SYS_UPDATE_RIGHT) {
			t.Errorf("opcode = %#x", op)
		}
	default:
		t.Error("live session not notified")
	}
	if !mhfcourse.CourseExists(12, live.courses) {
		t.Error("session courses not refreshed")
	}
}

func TestCovC_Teleport_Success(t *testing.T) {
	s := createMockSession(42, nil)
	c := covCChannel(54001, s)
	c.erupeConfig.SessionActions.AllowTeleport = true
	stage := NewStage("sl1Ns211p0a0u0")
	c.stages.Store(stage.id, stage)
	reg := NewLocalChannelRegistry([]*Server{c})
	if err := reg.Teleport(42, stage.id); err != nil {
		t.Fatal(err)
	}
	if s.stage != stage {
		t.Error("session not moved to the target stage")
	}
	if _, ok := stage.clients[s]; !ok {
		t.Error("session not registered as a stage client")
	}
}

var _ net.Conn = (*mockConn)(nil)
