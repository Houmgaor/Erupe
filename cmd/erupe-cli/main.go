// Command erupe-cli is a thin operator client for the Erupe HTTP API.
//
// It never talks to PostgreSQL directly and never speaks the game protocol:
// every action goes through /v2/admin/* with an operator token, so the server
// remains the single source of truth.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"
)

const defaultServer = "http://localhost:8080"

type cliConfig struct {
	Server string `json:"server"`
	Token  string `json:"token"`
}

type apiClient struct {
	server string
	token  string
	http   *http.Client
}

type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func usage(w io.Writer) {
	_, _ = fmt.Fprint(w, `erupe-cli - operator client for the Erupe HTTP API

Usage:
  erupe-cli [--server URL] [--token TOKEN] [--json] <command> [options]

Commands:
  login --username USER [--password PASS]   Store an operator session token
  status                                     Show API health and version
  version                                    Show the API version payload
  players                                    List connected players

  key list|create|revoke                     Manage scoped API keys (recommended for scripts)

  users [--q TEXT] [--limit N]               Search accounts
  op <userID> on|off                         Grant or revoke operator rights
  rights <userID> <mask>                     Set the in-game rights mask
  ban <userID> [--expires RFC3339]           Ban (permanent without --expires)
  unban <userID>                             Lift a ban

  mail --to IDS | --user ID | --all          Send a system mail, in each player's language
     --subject TEXT [--body TEXT]              TEXT is a string or a JSON {"en":..,"jp":..} map
  lang <userID> <en|jp|fr|es|zh>             Set a player's language
  lang <userID> --clear                      Back to the server default

  notice list [--all]                        List login notices
  notice add --body TEXT [--expires RFC3339] Create a runtime notice
  notice delete <id>                         Delete a notice

  distribution list|get <id>                 List or show distributions
  distribution add --items 123:1,456:2 ...   Create a gift distribution
  distribution delete <id>                   Delete a distribution

  event list                                 List running events
  event start <festa|diva|vs|mezfes>         Start an event
  event stop <festa|diva|vs|mezfes>          Stop an event

  snapshots list <charID>                   List a character's save snapshots
  snapshots get <charID> <id> [-o FILE]     Download one (compressed blob)
  snapshots restore <charID> <id> --yes     Put a snapshot back (player logged out)

  kick <charID> [--reason TEXT]             Disconnect a player (not a ban)
  reload-stage [--channel PORT] <stageId>    Re-send the stage to everyone in it
  course <userID> --name HL [--off]          Toggle a subscription course
  keyquest <charID> --kqf <32 hex>           Override the key quest (off by default)
  teleport <charID> --stage <stageId>        Move a player to a stage (off by default)

  content reload                             Reload game-data content files
  shop list <type>/<id>                      List a shop tab (warns past 256 rows)
  shop add <type>/<id> --id N --item N ...   Add a shop row
  shop set <type>/<id> --id N [--cost N] ... Change a shop row
  shop delete <type>/<id> --id N             Delete a shop row
  eventquest list                            List event quests
  eventquest set --id N [--at RFC3339] ...   Change an event quest
  eventquest reset [--at RFC3339]            Restart the rotation for every row
  config show                                Show the editable configuration
  audit [--limit N] [--actor ID]             Read the operator audit trail

  ravi status                                Show Raviente state per channel
  ravi start [--channel PORT]                Start the Great Slaying
  ravi stop [--channel PORT] [--force]       Reset the Great Slaying

  help                                       Show this help

Configuration:
  The token is read from --token, ERUPE_API_TOKEN, or the config file
  (default: $XDG_CONFIG_HOME/erupe/cli.json, override with ERUPE_CLI_CONFIG).
  The server is read from --server, ERUPE_SERVER, the config file, or
  http://localhost:8080.
`)
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}

	switch args[0] {
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	case "login":
		return cmdLogin(args[1:], stdout, stderr)
	case "status":
		return cmdStatus(args[1:], stdout, stderr)
	case "players":
		return cmdPlayers(args[1:], stdout, stderr)
	case "ravi":
		return cmdRavi(args[1:], stdout, stderr)
	case "key":
		return cmdKey(args[1:], stdout, stderr)
	case "version":
		return cmdVersion(args[1:], stdout, stderr)
	case "users":
		return cmdUsers(args[1:], stdout, stderr)
	case "op":
		return cmdOp(args[1:], stdout, stderr)
	case "rights":
		return cmdRights(args[1:], stdout, stderr)
	case "ban":
		return cmdBan(args[1:], stdout, stderr)
	case "unban":
		return cmdUnban(args[1:], stdout, stderr)
	case "notice":
		return cmdNotice(args[1:], stdout, stderr)
	case "distribution":
		return cmdDistribution(args[1:], stdout, stderr)
	case "event":
		return cmdEvent(args[1:], stdout, stderr)
	case "shop":
		return cmdShop(args[1:], stdout, stderr)
	case "snapshots":
		return cmdSnapshots(args[1:], stdout, stderr)
	case "mail":
		return cmdMail(args[1:], stdout, stderr)
	case "lang":
		return cmdLang(args[1:], stdout, stderr)
	case "eventquest":
		return cmdEventQuest(args[1:], stdout, stderr)
	case "content":
		return cmdContent(args[1:], stdout, stderr)
	case "kick":
		return cmdKick(args[1:], stdout, stderr)
	case "reload-stage":
		return cmdReloadStage(args[1:], stdout, stderr)
	case "course":
		return cmdCourse(args[1:], stdout, stderr)
	case "keyquest":
		return cmdKeyQuest(args[1:], stdout, stderr)
	case "teleport":
		return cmdTeleport(args[1:], stdout, stderr)
	case "config":
		return cmdConfig(args[1:], stdout, stderr)
	case "audit":
		return cmdAudit(args[1:], stdout, stderr)
	default:
		writef(stderr, "unknown command %q\n\n", args[0])
		usage(stderr)
		return 2
	}
}

// globalFlags are accepted by every subcommand.
type globalFlags struct {
	server string
	token  string
	json   bool
}

func addGlobalFlags(fs *flag.FlagSet) *globalFlags {
	g := &globalFlags{}
	fs.StringVar(&g.server, "server", "", "API base URL (default http://localhost:8080)")
	fs.StringVar(&g.token, "token", "", "API token (default ERUPE_API_TOKEN or config file)")
	fs.BoolVar(&g.json, "json", false, "print raw JSON")
	return g
}

func (g *globalFlags) client() *apiClient {
	cfg := loadConfig()
	server := firstNonEmpty(g.server, os.Getenv("ERUPE_SERVER"), cfg.Server, defaultServer)
	token := firstNonEmpty(g.token, os.Getenv("ERUPE_API_TOKEN"), cfg.Token)
	return &apiClient{
		server: strings.TrimRight(server, "/"),
		token:  token,
		http:   &http.Client{Timeout: 15 * time.Second},
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func cmdLogin(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	username := fs.String("username", "", "operator username")
	password := fs.String("password", "", "operator password (or ERUPE_PASSWORD)")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	if *username == "" {
		writeln(stderr, "login: --username is required")
		return 2
	}
	pass := firstNonEmpty(*password, os.Getenv("ERUPE_PASSWORD"))
	if pass == "" {
		writeln(stderr, "login: provide --password or ERUPE_PASSWORD")
		return 2
	}

	client := g.client()
	var resp struct {
		Token string `json:"token"`
	}
	if _, err := client.request(http.MethodPost, "/v2/login",
		map[string]string{"username": *username, "password": pass}, &resp); err != nil {
		writef(stderr, "login failed: %v\n", err)
		return 1
	}
	if resp.Token == "" {
		writeln(stderr, "login failed: empty token in response")
		return 1
	}

	cfg := loadConfig()
	cfg.Server = client.server
	cfg.Token = resp.Token
	if err := saveConfig(cfg); err != nil {
		writef(stderr, "login succeeded but saving the token failed: %v\n", err)
		writef(stderr, "set ERUPE_API_TOKEN=%s to use it for this session\n", resp.Token)
		return 1
	}
	writef(stdout, "Logged in as %s. Token saved to %s.\n", *username, configPath())
	return 0
}

func cmdStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	client := g.client()

	var health map[string]interface{}
	_, err := client.request(http.MethodGet, "/health", nil, &health)
	if err != nil {
		writef(stderr, "health check failed: %v\n", err)
		return 1
	}
	var version struct {
		Name       string `json:"name"`
		Version    string `json:"version"`
		Commit     string `json:"commit"`
		ClientMode string `json:"clientMode"`
	}
	if _, err := client.request(http.MethodGet, "/v2/version", nil, &version); err != nil {
		writef(stderr, "version request failed: %v\n", err)
		return 1
	}

	if g.json {
		printJSON(stdout, map[string]interface{}{"health": health, "version": version})
		return 0
	}
	writef(stdout, "Server:      %s\n", client.server)
	writef(stdout, "Health:      %v\n", health["status"])
	writef(stdout, "Version:     %s %s (%s)\n", version.Name, version.Version, version.Commit)
	writef(stdout, "Client mode: %s\n", version.ClientMode)
	return 0
}

func cmdPlayers(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("players", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	client := g.client()

	var resp struct {
		Players []struct {
			CharID      uint32 `json:"charId"`
			Name        string `json:"name"`
			ChannelPort uint16 `json:"channelPort"`
			StageID     string `json:"stageId"`
			Playtime    uint32 `json:"playtime"`
		} `json:"players"`
	}
	raw, err := client.request(http.MethodGet, "/v2/admin/players", nil, &resp)
	if err != nil {
		writef(stderr, "players: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	if len(resp.Players) == 0 {
		writeln(stdout, "No players connected.")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	writeln(tw, "CHAR ID\tNAME\tCHANNEL\tSTAGE\tPLAYTIME")
	for _, p := range resp.Players {
		writef(tw, "%d\t%s\t%d\t%s\t%s\n",
			p.CharID, p.Name, p.ChannelPort, p.StageID, formatPlaytime(p.Playtime))
	}
	_ = tw.Flush()
	return 0
}

func cmdRavi(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeln(stderr, "ravi: expected status, start or stop")
		return 2
	}
	switch args[0] {
	case "status":
		return cmdRaviStatus(args[1:], stdout, stderr)
	case "start":
		return cmdRaviStart(args[1:], stdout, stderr)
	case "stop":
		return cmdRaviStop(args[1:], stdout, stderr)
	default:
		writef(stderr, "ravi: unknown subcommand %q\n", args[0])
		return 2
	}
}

type ravienteState struct {
	ChannelID   uint16  `json:"channelId"`
	ChannelPort uint16  `json:"channelPort"`
	GlobalID    string  `json:"globalId"`
	Semaphore   string  `json:"semaphore"`
	Players     int     `json:"players"`
	Started     bool    `json:"started"`
	Multiplier  float64 `json:"multiplier"`
	PostTime    uint32  `json:"postTime"`
	StartTime   uint32  `json:"startTime"`
}

func cmdRaviStatus(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ravi status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	client := g.client()

	var resp struct {
		Channels []ravienteState `json:"channels"`
	}
	raw, err := client.request(http.MethodGet, "/v2/admin/raviente", nil, &resp)
	if err != nil {
		writef(stderr, "ravi status: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	writeln(tw, "CHANNEL\tSEMAPHORE\tPLAYERS\tSTARTED\tMULTIPLIER\tPOST\tSTART")
	for _, c := range resp.Channels {
		writef(tw, "%d\t%s\t%d\t%v\t%.2fx\t%d\t%d\n",
			c.ChannelPort, orDash(c.Semaphore), c.Players, c.Started, c.Multiplier, c.PostTime, c.StartTime)
	}
	_ = tw.Flush()
	return 0
}

func cmdRaviStart(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ravi start", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	channel := fs.Uint("channel", 0, "channel port (0 = auto-select)")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	client := g.client()

	var state ravienteState
	raw, err := client.request(http.MethodPut, "/v2/admin/raviente/start",
		map[string]uint16{"channel": uint16(*channel)}, &state)
	if err != nil {
		writef(stderr, "ravi start: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	writef(stdout, "Great Slaying started on channel %d (%d players, %.2fx).\n",
		state.ChannelPort, state.Players, state.Multiplier)
	return 0
}

func cmdRaviStop(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ravi stop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	channel := fs.Uint("channel", 0, "channel port (0 = auto-select)")
	force := fs.Bool("force", false, "reset even if players are signed up")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	client := g.client()

	_, err := client.request(http.MethodDelete, "/v2/admin/raviente/stop",
		map[string]interface{}{"channel": uint16(*channel), "force": *force}, nil)
	if err != nil {
		writef(stderr, "ravi stop: %v\n", err)
		return 1
	}
	writeln(stdout, "Great Slaying state reset.")
	return 0
}

func (c *apiClient) request(method, path string, body interface{}, out interface{}) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, c.server+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e apiError
		if json.Unmarshal(data, &e) == nil && e.Message != "" {
			return nil, fmt.Errorf("%s: %s", e.Error, e.Message)
		}
		return nil, fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
	}
	return data, nil
}

// writef and writeln are best-effort output helpers: CLI writes to stdout or
// stderr, and there is nothing useful to do if the terminal is gone.
func writef(w io.Writer, format string, args ...interface{}) {
	_, _ = fmt.Fprintf(w, format, args...)
}

func writeln(w io.Writer, args ...interface{}) {
	_, _ = fmt.Fprintln(w, args...)
}

func printJSON(w io.Writer, v interface{}) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		writef(w, "%v\n", v)
		return
	}
	writeln(w, string(data))
}

func formatPlaytime(seconds uint32) string {
	return fmt.Sprintf("%dh%02dm", seconds/3600, (seconds%3600)/60)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func configPath() string {
	if p := os.Getenv("ERUPE_CLI_CONFIG"); p != "" {
		return p
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "erupe-cli.json"
	}
	return filepath.Join(dir, "erupe", "cli.json")
}

func loadConfig() cliConfig {
	var cfg cliConfig
	data, err := os.ReadFile(configPath())
	if err != nil {
		return cfg
	}
	_ = json.Unmarshal(data, &cfg)
	return cfg
}

func saveConfig(cfg cliConfig) error {
	path := configPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
