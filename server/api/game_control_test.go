package api

import (
	"errors"
	"net/http"
	"testing"

	"erupe-ce/server/gamecontrol"
)

type fakeGameControl struct {
	players []gamecontrol.Player
	states  []gamecontrol.RavienteState

	startErr     error
	stopErr      error
	startedPort  uint16
	stoppedPort  uint16
	stoppedForce bool

	// Session actions (#53 phase 3): see game_control_fake_sessions_test.go.
	calls       []sessionCall
	kickErr     error
	reloadErr   error
	reloaded    int
	courseErr   error
	keyQuestErr error
	teleportErr error
}

func (f *fakeGameControl) Players() []gamecontrol.Player { return f.players }
func (f *fakeGameControl) Raviente() []gamecontrol.RavienteState {
	return f.states
}

func (f *fakeGameControl) StartRaviente(port uint16) (gamecontrol.RavienteState, error) {
	f.startedPort = port
	if f.startErr != nil {
		return gamecontrol.RavienteState{}, f.startErr
	}
	return gamecontrol.RavienteState{ChannelPort: port, Started: true, Players: 3}, nil
}

func (f *fakeGameControl) StopRaviente(port uint16, force bool) error {
	f.stoppedPort = port
	f.stoppedForce = force
	return f.stopErr
}

func TestAdminPlayersUnavailableWithoutGameControl(t *testing.T) {
	s, _ := adminTestServer(t)
	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/players", nil)
	if rr.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rr.Code)
	}
}

func TestAdminPlayers(t *testing.T) {
	s, _ := adminTestServer(t)
	s.SetGameControl(&fakeGameControl{players: []gamecontrol.Player{
		{CharID: 42, Name: "Hunter", ChannelPort: 54004, StageID: "hs_l0u111111k5"},
	}})

	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/players", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Players []gamecontrol.Player `json:"players"`
	}
	decodeInto(t, rr, &resp)
	if len(resp.Players) != 1 || resp.Players[0].Name != "Hunter" {
		t.Errorf("unexpected players: %+v", resp.Players)
	}
}

func TestAdminRavienteStatus(t *testing.T) {
	s, _ := adminTestServer(t)
	s.SetGameControl(&fakeGameControl{states: []gamecontrol.RavienteState{
		{ChannelPort: 54004, Semaphore: "hs_l0u111111k5", Players: 3},
	}})

	rr := adminRequest(t, s, http.MethodGet, "/v2/admin/raviente", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		Channels []gamecontrol.RavienteState `json:"channels"`
	}
	decodeInto(t, rr, &resp)
	if len(resp.Channels) != 1 || resp.Channels[0].Semaphore != "hs_l0u111111k5" {
		t.Errorf("unexpected channels: %+v", resp.Channels)
	}
}

func TestAdminStartRaviente(t *testing.T) {
	s, _ := adminTestServer(t)
	fake := &fakeGameControl{}
	s.SetGameControl(fake)

	rr := adminRequest(t, s, http.MethodPut, "/v2/admin/raviente/start", map[string]interface{}{"channel": 54004})
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	if fake.startedPort != 54004 {
		t.Errorf("started port = %d, want 54004", fake.startedPort)
	}
	var state gamecontrol.RavienteState
	decodeInto(t, rr, &state)
	if !state.Started {
		t.Error("response should report the started state")
	}
}

func TestAdminStartRavienteAcceptsQueryChannel(t *testing.T) {
	s, _ := adminTestServer(t)
	fake := &fakeGameControl{}
	s.SetGameControl(fake)

	rr := adminRequest(t, s, http.MethodPost, "/v2/admin/raviente/start?channel=54005", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	if fake.startedPort != 54005 {
		t.Errorf("started port = %d, want 54005", fake.startedPort)
	}
}

func TestAdminStartRavienteConflict(t *testing.T) {
	s, _ := adminTestServer(t)
	s.SetGameControl(&fakeGameControl{startErr: gamecontrol.ErrNoPlayers})

	rr := adminRequest(t, s, http.MethodPut, "/v2/admin/raviente/start", map[string]interface{}{"channel": 54004})
	if rr.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409", rr.Code)
	}
}

func TestAdminStartRavienteUnknownChannel(t *testing.T) {
	s, _ := adminTestServer(t)
	s.SetGameControl(&fakeGameControl{startErr: gamecontrol.ErrChannelNotFound})

	rr := adminRequest(t, s, http.MethodPut, "/v2/admin/raviente/start", map[string]interface{}{"channel": 54999})
	if rr.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rr.Code)
	}
}

func TestAdminStopRaviente(t *testing.T) {
	s, _ := adminTestServer(t)
	fake := &fakeGameControl{}
	s.SetGameControl(fake)

	rr := adminRequest(t, s, http.MethodDelete, "/v2/admin/raviente/stop", map[string]interface{}{
		"channel": 54004,
		"force":   true,
	})
	if rr.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rr.Code, rr.Body.String())
	}
	if fake.stoppedPort != 54004 || !fake.stoppedForce {
		t.Errorf("stopped port=%d force=%v", fake.stoppedPort, fake.stoppedForce)
	}
}

func TestAdminStopRavientePlayersSignedUp(t *testing.T) {
	s, _ := adminTestServer(t)
	s.SetGameControl(&fakeGameControl{stopErr: gamecontrol.ErrPlayersSignedUp})

	rr := adminRequest(t, s, http.MethodDelete, "/v2/admin/raviente/stop", map[string]interface{}{"channel": 54004})
	if rr.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409", rr.Code)
	}
}

func TestAdminStartRavienteInvalidChannel(t *testing.T) {
	s, _ := adminTestServer(t)
	s.SetGameControl(&fakeGameControl{})

	rr := adminRequest(t, s, http.MethodPut, "/v2/admin/raviente/start?channel=abc", nil)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rr.Code)
	}
}

func TestGameControlErrorsAreClassified(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{gamecontrol.ErrChannelNotFound, http.StatusNotFound},
		{gamecontrol.ErrNoPlayers, http.StatusConflict},
		{gamecontrol.ErrAlreadyStarted, http.StatusConflict},
		{gamecontrol.ErrPlayersSignedUp, http.StatusConflict},
		{errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		if got := gameControlStatus(tt.err); got != tt.want {
			t.Errorf("gameControlStatus(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}
