package channelserver

import (
	"errors"
	"testing"

	"erupe-ce/server/gamecontrol"
)

// raviSemaphoreForTest creates a Raviente semaphore whose clients can safely
// receive packets (notifyRaviente uses QueueSendNonBlocking).
func raviSemaphoreForTest(server *Server, name string, count int) *Semaphore {
	sema := &Semaphore{name: name, clients: make(map[*Session]uint32, count)}
	for i := 0; i < count; i++ {
		conn := &mockConn{}
		session := createTestSessionForServer(server, conn, uint32(i+1), "Player")
		sema.clients[session] = session.charID
	}
	return sema
}

func TestLocalChannelRegistry_Players(t *testing.T) {
	server := createMockServerWithRaviente()
	server.ID = 4100
	server.Port = 54004

	conn := &mockConn{}
	session := createTestSessionForServer(server, conn, 42, "Hunter")
	session.playtime = 120
	server.sessions[conn] = session

	registry := NewLocalChannelRegistry([]*Server{server})
	players := registry.Players()
	if len(players) != 1 {
		t.Fatalf("Players() returned %d entries, want 1", len(players))
	}
	got := players[0]
	if got.CharID != 42 || got.Name != "Hunter" || got.ChannelPort != 54004 || got.Playtime != 120 {
		t.Errorf("unexpected player snapshot: %+v", got)
	}
}

func TestLocalChannelRegistry_RavienteState(t *testing.T) {
	server := createMockServerWithRaviente()
	server.ID = 4100
	server.Port = 54004
	server.GlobalID = "02"
	server.semaphore["hs_l0u111111k5"] = raviSemaphoreForTest(server, "hs_l0u111111k5", 2)
	server.raviente.register[3] = 500

	registry := NewLocalChannelRegistry([]*Server{server})
	states := registry.Raviente()
	if len(states) != 1 {
		t.Fatalf("Raviente() returned %d entries, want 1", len(states))
	}
	state := states[0]
	if state.ChannelPort != 54004 || state.GlobalID != "02" {
		t.Errorf("channel identity: %+v", state)
	}
	if state.Semaphore != "hs_l0u111111k5" || state.Players != 2 {
		t.Errorf("semaphore state: %+v", state)
	}
	if state.Started {
		t.Error("fresh Raviente state must not be started")
	}
	if state.PostTime != 500 {
		t.Errorf("PostTime = %d, want 500", state.PostTime)
	}
	if state.Multiplier != 2 {
		t.Errorf("Multiplier = %v, want 2", state.Multiplier)
	}
}

func TestLocalChannelRegistry_StartRaviente(t *testing.T) {
	server := createMockServerWithRaviente()
	server.ID = 4100
	server.Port = 54004
	server.semaphore["hs_l0u111111k5"] = raviSemaphoreForTest(server, "hs_l0u111111k5", 0)
	server.raviente.register[3] = 500

	registry := NewLocalChannelRegistry([]*Server{server})
	state, err := registry.StartRaviente(54004)
	if err != nil {
		t.Fatalf("StartRaviente: %v", err)
	}
	if !state.Started || state.StartTime != 500 || state.PostTime != 500 {
		t.Errorf("unexpected state after start: %+v", state)
	}

	if _, err := registry.StartRaviente(54004); !errors.Is(err, gamecontrol.ErrAlreadyStarted) {
		t.Errorf("second StartRaviente error = %v, want ErrAlreadyStarted", err)
	}
}

func TestLocalChannelRegistry_StartRavienteNoPlayers(t *testing.T) {
	server := createMockServerWithRaviente()
	server.Port = 54004

	registry := NewLocalChannelRegistry([]*Server{server})
	if _, err := registry.StartRaviente(54004); !errors.Is(err, gamecontrol.ErrNoPlayers) {
		t.Errorf("StartRaviente error = %v, want ErrNoPlayers", err)
	}
}

func TestLocalChannelRegistry_StartRavienteUnknownChannel(t *testing.T) {
	server := createMockServerWithRaviente()

	registry := NewLocalChannelRegistry([]*Server{server})
	if _, err := registry.StartRaviente(54999); !errors.Is(err, gamecontrol.ErrChannelNotFound) {
		t.Errorf("StartRaviente error = %v, want ErrChannelNotFound", err)
	}
}

func TestLocalChannelRegistry_StartRavienteAutoChannel(t *testing.T) {
	first := createMockServerWithRaviente()
	first.Port = 54001
	second := createMockServerWithRaviente()
	second.Port = 54002
	second.semaphore["hs_l0u123456k5"] = raviSemaphoreForTest(second, "hs_l0u123456k5", 3)
	second.raviente.register[3] = 250

	registry := NewLocalChannelRegistry([]*Server{first, second})
	state, err := registry.StartRaviente(0)
	if err != nil {
		t.Fatalf("StartRaviente(0): %v", err)
	}
	if state.ChannelPort != 54002 || !state.Started {
		t.Errorf("auto-selected wrong channel: %+v", state)
	}
}

func TestLocalChannelRegistry_StopRaviente(t *testing.T) {
	server := createMockServerWithRaviente()
	server.Port = 54004
	server.semaphore["hs_l0u111111k5"] = raviSemaphoreForTest(server, "hs_l0u111111k5", 1)
	server.raviente.register[1] = 500
	server.raviente.register[3] = 500
	oldID := server.raviente.id

	registry := NewLocalChannelRegistry([]*Server{server})
	if err := registry.StopRaviente(54004, false); !errors.Is(err, gamecontrol.ErrPlayersSignedUp) {
		t.Errorf("StopRaviente(force=false) error = %v, want ErrPlayersSignedUp", err)
	}

	if err := registry.StopRaviente(54004, true); err != nil {
		t.Fatalf("StopRaviente(force=true): %v", err)
	}
	if server.raviente.register[1] != 0 || server.raviente.register[3] != 0 {
		t.Error("forced reset must clear the register bank")
	}
	if server.raviente.id != oldID+1 {
		t.Errorf("Raviente id = %d, want %d", server.raviente.id, oldID+1)
	}

	// With no semaphore left, a non-forced reset is allowed.
	delete(server.semaphore, "hs_l0u111111k5")
	if err := registry.StopRaviente(54004, false); err != nil {
		t.Errorf("StopRaviente with no semaphore: %v", err)
	}
}
