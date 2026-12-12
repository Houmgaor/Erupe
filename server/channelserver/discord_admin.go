package channelserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"erupe-ce/server/gamecontrol"
)

// Discord admin slash commands (#53 phase 4).
//
// These are thin clients of the operator HTTP API, exactly like erupe-cli: they
// do not call the channel server's internals or the database, so a second
// process can serve them once the registry is remote. They authenticate with a
// dedicated operator API key (`Discord.AdminAPIKey`), never with a player
// session, so they can be revoked independently of any player and show up in
// the audit trail under their own key id.
//
// The API URL is resolved in this order, so a single-process server needs no
// configuration at all:
//
//  1. `Discord.AdminAPIURL`, when set;
//  2. `http://127.0.0.1:<API.Port>`, when the API is enabled in this process
//     (the default);
//  3. no admin client, and the commands answer "not configured".
//
// Permission gating happens twice, deliberately:
//
//   - Discord-side, per command: gated by `admin:users`, `admin:events` or
//     `admin:raviente`;
//   - server-side, by the key's scopes and by `users.op` on the key's owner.
//
// A Discord user allowed by the API key's scope can therefore do exactly what
// that key can do, and nothing more.

// discordAdminPermission maps each admin command to the scope it needs.
var discordAdminPermission = map[string]string{
	"status":      "read:players",
	"players":     "read:players",
	"ravi-start":  "admin:raviente",
	"ravi-stop":   "admin:raviente",
	"event-start": "admin:events",
	"event-stop":  "admin:events",
}

// adminAPI is the small surface of the operator API the Discord commands use.
type adminAPI interface {
	players() ([]gamecontrol.Player, error)
	raviente() ([]gamecontrol.RavienteState, error)
	startRaviente(port uint16) (gamecontrol.RavienteState, error)
	stopRaviente(port uint16, force bool) error
	startEvent(kind string) error
	stopEvent(kind string) (int64, error)
}

// httpAdminAPI is the HTTP implementation.
type httpAdminAPI struct {
	base   string
	token  string
	client *http.Client
}

func newHTTPAdminAPI(base, token string) *httpAdminAPI {
	return &httpAdminAPI{
		base:   strings.TrimRight(base, "/"),
		token:  token,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (a *httpAdminAPI) do(method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.base+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &e) == nil && e.Message != "" {
			return fmt.Errorf("%s: %s", e.Error, e.Message)
		}
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (a *httpAdminAPI) players() ([]gamecontrol.Player, error) {
	var resp struct {
		Players []gamecontrol.Player `json:"players"`
	}
	err := a.do(http.MethodGet, "/v2/admin/players", nil, &resp)
	return resp.Players, err
}

func (a *httpAdminAPI) raviente() ([]gamecontrol.RavienteState, error) {
	var resp struct {
		Channels []gamecontrol.RavienteState `json:"channels"`
	}
	err := a.do(http.MethodGet, "/v2/admin/raviente", nil, &resp)
	return resp.Channels, err
}

func (a *httpAdminAPI) startRaviente(port uint16) (gamecontrol.RavienteState, error) {
	var state gamecontrol.RavienteState
	err := a.do(http.MethodPost, "/v2/admin/raviente/start", map[string]uint16{"channel": port}, &state)
	return state, err
}

func (a *httpAdminAPI) stopRaviente(port uint16, force bool) error {
	return a.do(http.MethodPost, "/v2/admin/raviente/stop",
		map[string]any{"channel": port, "force": force}, nil)
}

func (a *httpAdminAPI) startEvent(kind string) error {
	return a.do(http.MethodPut, "/v2/admin/events/"+url.PathEscape(kind), map[string]any{}, nil)
}

func (a *httpAdminAPI) stopEvent(kind string) (int64, error) {
	var resp struct {
		Removed int64 `json:"removed"`
	}
	err := a.do(http.MethodDelete, "/v2/admin/events/"+url.PathEscape(kind), nil, &resp)
	return resp.Removed, err
}

// adminClient returns the configured HTTP admin client, or nil. Built once at
// Start so a hot-reloaded config does not leak clients.
func (c *Server) adminClient() *httpAdminAPI {
	if c.adminAPI != nil {
		return c.adminAPI
	}
	if c.erupeConfig == nil || c.erupeConfig.Discord.AdminAPIKey == "" {
		return nil
	}
	base := c.erupeConfig.Discord.AdminAPIURL
	if base == "" {
		if !c.erupeConfig.API.Enabled || c.erupeConfig.API.Port == 0 {
			return nil
		}
		base = fmt.Sprintf("http://127.0.0.1:%d", c.erupeConfig.API.Port)
	}
	c.adminAPI = newHTTPAdminAPI(base, c.erupeConfig.Discord.AdminAPIKey)
	return c.adminAPI
}

// runDiscordAdminCommand executes one admin slash command and returns the
// reply text. It is separated from the discordgo glue so it can be tested with
// a fake API client.
func runDiscordAdminCommand(api adminAPI, command string, options map[string]string) string {
	switch command {
	case "status":
		players, err := api.players()
		if err != nil {
			return "Failed to read server status: " + err.Error()
		}
		states, err := api.raviente()
		if err != nil {
			return "Failed to read Raviente state: " + err.Error()
		}
		started := 0
		for _, s := range states {
			if s.Started {
				started++
			}
		}
		return fmt.Sprintf("**%d player(s)** online across **%d channel(s)**; the Great Slaying is running on **%d**.",
			len(players), len(states), started)

	case "players":
		players, err := api.players()
		if err != nil {
			return "Failed to read players: " + err.Error()
		}
		if len(players) == 0 {
			return "No players connected."
		}
		const max = 30
		var b strings.Builder
		for i, p := range players {
			if i == max {
				fmt.Fprintf(&b, "…and %d more.", len(players)-max)
				break
			}
			fmt.Fprintf(&b, "`%d` **%s** — channel %d", p.CharID, p.Name, p.ChannelPort)
			if p.StageID != "" {
				fmt.Fprintf(&b, ", %s", p.StageID)
			}
			b.WriteString("\n")
		}
		return strings.TrimSpace(b.String())

	case "ravi-start":
		port, ok := parsePortOption(options["channel"])
		if !ok {
			return "The channel must be a port number, e.g. 54001 (omit it to pick automatically)."
		}
		state, err := api.startRaviente(port)
		if err != nil {
			return "Could not start the Great Slaying: " + err.Error()
		}
		return fmt.Sprintf("Great Slaying started on channel **%d** (%d signed up).",
			state.ChannelPort, state.Players)

	case "ravi-stop":
		port, ok := parsePortOption(options["channel"])
		if !ok {
			return "The channel must be a port number, e.g. 54001 (omit it to pick automatically)."
		}
		force := options["force"] == "true"
		if err := api.stopRaviente(port, force); err != nil {
			return "Could not stop the Great Slaying: " + err.Error()
		}
		return "Great Slaying state reset."

	case "event-start", "event-stop":
		kind := options["type"]
		if !isEventType(kind) {
			return "The event type must be one of: festa, diva, vs, mezfes."
		}
		if command == "event-start" {
			if err := api.startEvent(kind); err != nil {
				return "Could not start the event: " + err.Error()
			}
			return fmt.Sprintf("Event **%s** started.", kind)
		}
		removed, err := api.stopEvent(kind)
		if err != nil {
			return "Could not stop the event: " + err.Error()
		}
		return fmt.Sprintf("Event **%s** stopped (%d row(s) removed).", kind, removed)
	}

	slog.Debug("Unknown Discord admin command", "command", command)
	return "Unknown admin command."
}

func parsePortOption(raw string) (uint16, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	var port uint64
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
		port = port*10 + uint64(r-'0')
		if port > 65535 {
			return 0, false
		}
	}
	return uint16(port), true
}

func isEventType(kind string) bool {
	switch kind {
	case "festa", "diva", "vs", "mezfes":
		return true
	}
	return false
}

// errDiscordNotConfigured is returned when the admin commands are registered but
// no API key or URL was configured.
var errDiscordNotConfigured = errors.New(
	"discord admin commands are not configured: set Discord.AdminAPIKey (and Discord.AdminAPIURL if the API is not in this process)")
