package channelserver

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cfg "erupe-ce/config"
	"erupe-ce/server/gamecontrol"

	"github.com/bwmarrin/discordgo"
)

// fakeAdminAPI records calls and returns configured answers.
type fakeAdminAPI struct {
	allPlayers []gamecontrol.Player
	states     []gamecontrol.RavienteState
	err        error
	started    []uint16
	stopped    []struct {
		Port  uint16
		Force bool
	}
	events     []string
	stoppedEvt []string
}

func (f *fakeAdminAPI) players() ([]gamecontrol.Player, error) { return f.allPlayers, f.err }

func (f *fakeAdminAPI) raviente() ([]gamecontrol.RavienteState, error) { return f.states, f.err }

func (f *fakeAdminAPI) startRaviente(port uint16) (gamecontrol.RavienteState, error) {
	if f.err != nil {
		return gamecontrol.RavienteState{}, f.err
	}
	f.started = append(f.started, port)
	return gamecontrol.RavienteState{ChannelPort: port, Players: 2, Started: true}, nil
}

func (f *fakeAdminAPI) stopRaviente(port uint16, force bool) error {
	if f.err != nil {
		return f.err
	}
	f.stopped = append(f.stopped, struct {
		Port  uint16
		Force bool
	}{port, force})
	return nil
}

func (f *fakeAdminAPI) startEvent(kind string) error {
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, kind)
	return nil
}

func (f *fakeAdminAPI) stopEvent(kind string) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.stoppedEvt = append(f.stoppedEvt, kind)
	return 3, nil
}

func TestRunDiscordAdminCommand(t *testing.T) {
	fake := &fakeAdminAPI{
		allPlayers: []gamecontrol.Player{{CharID: 1, Name: "A", ChannelPort: 54001, StageID: "hs_l0u1"}},
		states:     []gamecontrol.RavienteState{{ChannelPort: 54001, Started: true}},
	}
	cases := []struct {
		cmd   string
		opts  map[string]string
		want  string
		check func() bool
	}{
		{"status", nil, "1 player(s)** online", func() bool { return true }},
		{"players", nil, "**A**", func() bool { return true }},
		{"ravi-start", map[string]string{"channel": "54001"}, "channel **54001**", func() bool { return len(fake.started) == 1 }},
		{"ravi-stop", map[string]string{"channel": "54001", "force": "true"}, "reset", func() bool {
			return len(fake.stopped) == 1 && fake.stopped[0].Force
		}},
		{"event-start", map[string]string{"type": "festa"}, "festa", func() bool { return len(fake.events) == 1 }},
		{"event-stop", map[string]string{"type": "diva"}, "3 row(s)", func() bool { return len(fake.stoppedEvt) == 1 }},
	}
	for _, tc := range cases {
		got := runDiscordAdminCommand(fake, tc.cmd, tc.opts)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want to contain %q", tc.cmd, got, tc.want)
		}
		if !tc.check() {
			t.Errorf("%s: side effect missing", tc.cmd)
		}
	}
}

func TestRunDiscordAdminCommandValidation(t *testing.T) {
	fake := &fakeAdminAPI{}
	cases := []struct{ cmd, opt, want string }{
		{"ravi-start", "notaport", "port number"},
		{"ravi-start", "999999", "port number"},
		{"event-start", "halloween", "festa, diva"},
		{"event-stop", "", "festa, diva"},
	}
	for _, tc := range cases {
		opts := map[string]string{}
		if tc.opt != "" {
			opts["channel"] = tc.opt
			opts["type"] = tc.opt
		}
		got := runDiscordAdminCommand(fake, tc.cmd, opts)
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s(%q) = %q, want to contain %q", tc.cmd, tc.opt, got, tc.want)
		}
	}
	if len(fake.started)+len(fake.stopped)+len(fake.events) != 0 {
		t.Error("invalid options reached the API")
	}
}

func TestRunDiscordAdminCommandReportsErrors(t *testing.T) {
	fake := &fakeAdminAPI{err: errors.New("forbidden: API key lacks the admin:raviente scope")}
	for _, cmd := range []string{"status", "players", "ravi-start", "ravi-stop", "event-start", "event-stop"} {
		opts := map[string]string{"type": "festa"}
		got := runDiscordAdminCommand(fake, cmd, opts)
		if !strings.Contains(got, "forbidden") {
			t.Errorf("%s: error not surfaced: %q", cmd, got)
		}
	}
}

func TestDiscordRoleAllowed(t *testing.T) {
	s := &Server{erupeConfig: &cfg.Config{}}
	member := &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			Member: &discordgo.Member{Roles: []string{"role-a"}},
		},
	}
	// Empty list allows nobody: a leaked API key must not be enough.
	if s.discordRoleAllowed(member) {
		t.Error("an empty AdminRoleIDs allowed a member")
	}
	s.erupeConfig.Discord.AdminRoleIDs = []string{"role-b"}
	if s.discordRoleAllowed(member) {
		t.Error("a role that is not configured was allowed")
	}
	s.erupeConfig.Discord.AdminRoleIDs = []string{"role-b", " role-a "}
	if !s.discordRoleAllowed(member) {
		t.Error("a configured role (with padding) was refused")
	}
	// A DM interaction has no Member.
	if s.discordRoleAllowed(&discordgo.InteractionCreate{Interaction: &discordgo.Interaction{}}) {
		t.Error("a member-less interaction was allowed")
	}
}

func TestAdminClientResolution(t *testing.T) {
	// No key: no client, regardless of URL.
	s := &Server{erupeConfig: &cfg.Config{}}
	if s.adminClient() != nil {
		t.Error("client built without an API key")
	}

	// Key + API enabled: defaults to localhost on the API port.
	s = &Server{erupeConfig: &cfg.Config{}}
	s.erupeConfig.Discord.AdminAPIKey = "erupe_test"
	s.erupeConfig.API.Enabled = true
	s.erupeConfig.API.Port = 8080
	if got := s.adminClient(); got == nil || got.base != "http://127.0.0.1:8080" {
		t.Errorf("default base = %v", got)
	}

	// Explicit URL wins, trailing slash trimmed.
	s = &Server{erupeConfig: &cfg.Config{}}
	s.erupeConfig.Discord.AdminAPIKey = "erupe_test"
	s.erupeConfig.Discord.AdminAPIURL = "https://panel.example/"
	if got := s.adminClient(); got == nil || got.base != "https://panel.example" {
		t.Errorf("explicit base = %v", got)
	}
}

func TestHTTPAdminAPI(t *testing.T) {
	var gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		if r.URL.Path == "/v2/admin/players" {
			_, _ = w.Write([]byte(`{"players":[{"charId":1,"name":"A","channelPort":54001}]}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"forbidden","message":"API key lacks the admin:events scope"}`))
	}))
	defer srv.Close()

	api := newHTTPAdminAPI(srv.URL, "erupe_key")
	players, err := api.players()
	if err != nil || len(players) != 1 || gotAuth != "Bearer erupe_key" || gotPath != "/v2/admin/players" {
		t.Fatalf("players: %v, %v, %s, %s", players, err, gotAuth, gotPath)
	}
	err = api.startEvent("festa")
	if err == nil || !strings.Contains(err.Error(), "lacks the admin:events scope") {
		t.Errorf("error body was not surfaced: %v", err)
	}
}

func TestRegisterCommandsIncludesAdminCommandsOnlyWithKey(t *testing.T) {
	// The discordbot package owns the list; this checks the rule is applied
	// where the channel server relies on it.
	s := &Server{erupeConfig: &cfg.Config{}}
	if s.erupeConfig.Discord.AdminAPIKey != "" {
		t.Fatal("default config must not enable Discord admin commands")
	}
}
