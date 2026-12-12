package config

import (
	"bytes"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type Mode int

const (
	S1 Mode = iota + 1
	S15
	S2
	S25
	S3
	S35
	S4
	S5
	S55
	S6
	S7
	S8
	S85
	S9
	S10
	F1
	F2
	F3
	F4
	F5
	G1
	G2
	G3
	G31
	G32
	GG
	G5
	G51
	G52
	G6
	G61
	G7
	G8
	G81
	G9
	G91
	G10
	G101
	Z1
	Z2
	ZZ
)

var versionStrings = []string{"S1.0", "S1.5", "S2.0", "S2.5", "S3.0", "S3.5", "S4.0", "S5.0", "S5.5", "S6.0", "S7.0",
	"S8.0", "S8.5", "S9.0", "S10", "FW.1", "FW.2", "FW.3", "FW.4", "FW.5", "G1", "G2", "G3", "G3.1", "G3.2", "GG", "G5",
	"G5.1", "G5.2", "G6", "G6.1", "G7", "G8", "G8.1", "G9", "G9.1", "G10", "G10.1", "Z1", "Z2", "ZZ"}

func (m Mode) String() string {
	return versionStrings[m]
}

// Config holds the global server-wide config.
type Config struct {
	Host                      string `mapstructure:"Host"`
	BinPath                   string `mapstructure:"BinPath"`
	ContentPath               string `mapstructure:"ContentPath"` // Directory of <table>/*.json content files synchronised into the database (see server/migrations/content.go); empty = <BinPath>/content
	Language                  string
	DisableShutdownCountdown  bool     `mapstructure:"DisableShutdownCountdown"` // Skip the in-game shutdown countdown (lets scripts restart the server unattended). Replaces the deprecated DisableSoftCrash, which is ignored.
	ShutdownCountdownSeconds  int      // Seconds to count down before shutting down (default 10; ignored when DisableShutdownCountdown is true)
	ShutdownDrainSeconds      int      // Additional seconds to wait for sessions to disconnect naturally before force-closing (default 30)
	HideLoginNotice           bool     // Hide the Erupe notice on login
	LoginNotices              []string // MHFML string of the login notices displayed
	PatchServerManifest       string   // Manifest patch server override
	PatchServerFile           string   // File patch server override
	DeleteOnSaveCorruption    bool     // Attempts to save corrupted data will flag the save for deletion
	DisableSaveIntegrityCheck bool     // Skip SHA-256 hash verification on load (needed for cross-server save transfers)
	SavedataExport            SavedataExportOptions
	SessionActions            SessionActionsOptions
	Prometheus                PrometheusOptions
	ClientMode                string
	RealClientMode            Mode   `mapstructure:"-"` // Derived from ClientMode
	QuestCacheExpiry          int    // Number of seconds to keep quest data cached
	CommandPrefix             string // The prefix for commands
	AutoCreateAccount         bool   // Automatically create accounts if they don't exist
	LoopDelay                 int    // Delay in milliseconds between each loop iteration
	DefaultCourses            []uint16
	EarthStatus               int32
	EarthID                   int32
	EarthMonsters             []int32
	SaveDumps                 SaveDumpOptions
	SavedataBackups           SavedataBackupsOptions
	Screenshots               ScreenshotsOptions
	Capture                   CaptureOptions

	DebugOptions    DebugOptions
	GameplayOptions GameplayOptions
	Discord         Discord
	BinSync         BinSync
	Commands        []Command
	Courses         []Course
	Database        Database
	Sign            Sign
	API             API
	Channel         Channel
	Entrance        Entrance

	// The file LoadConfig read, and its contents at that time. The config
	// editor compares them with the file on disk to tell which saved
	// changes are still waiting for a restart.
	FilePath string `mapstructure:"-"`
	FileData []byte `mapstructure:"-"`

	// resolvedBinPath caches ResolveBinPath(BinPath), set once by LoadConfig:
	// resolving "bin" checks bin/quests, too slow to repeat per request.
	resolvedBinPath string
}

// DefaultBinPath is the directory new installs use for quest/scenario/road
// data. It replaces the historic "bin" default, which predates JSON support
// (see server/binsync) and no longer describes what's actually stored there
// — this name is meant to read clearly to a non-technical server operator
// dragging files into place.
const DefaultBinPath = "game-data"

// legacyBinPath is the old default. ResolveBinPath falls back to it
// automatically whenever it's already populated, so upgrading past this
// rename requires no config.json edits on existing installs.
const legacyBinPath = "bin"

// ResolvedBinPath returns the directory Erupe should actually read
// quest/scenario/road data from. See ResolveBinPath for the resolution
// rule; this is the same logic, applied to this Config's BinPath. The
// result is computed once by LoadConfig; a Config built another way
// resolves on each call.
func (c *Config) ResolvedBinPath() string {
	if c.resolvedBinPath != "" {
		return c.resolvedBinPath
	}
	return ResolveBinPath(c.BinPath)
}

// ContentSubdir is the directory under the quest-data directory that holds
// content files when ContentPath is not set.
const ContentSubdir = "content"

// ResolvedContentPath returns the directory of content files (shop rows,
// prize lists… as <table>/*.json, see server/migrations/content.go):
// ContentPath when set, else "content" inside ResolvedBinPath so an
// operator finds all editable game data in one place. The directory need
// not exist; nothing is synchronised when it doesn't.
func (c *Config) ResolvedContentPath() string {
	if c.ContentPath != "" {
		return c.ContentPath
	}
	return filepath.Join(c.ResolvedBinPath(), ContentSubdir)
}

// ResolveBinPath decides which directory to use given a configured BinPath
// value (typically Config.BinPath, or "bin" as a sentinel when no config
// exists yet, e.g. in the setup wizard or cmd/binsync before config.json is
// read). An explicitly configured path other than the historic "bin"
// default is always honored as-is — this only ever second-guesses "bin"
// itself, since that's the one value that's ambiguous between "the operator
// deliberately chose bin" and "this is just what Viper defaults to."
//
//   - If a legacy bin/ directory already has quest data in it, keep using
//     it, so existing installs upgrade with zero config changes.
//   - Otherwise, use DefaultBinPath — covering both fresh installs (nothing
//     on disk yet) and installs that have already migrated to it.
func ResolveBinPath(configured string) string {
	if configured != legacyBinPath {
		return configured
	}
	if hasQuestData(legacyBinPath) {
		return legacyBinPath
	}
	return DefaultBinPath
}

// hasQuestData reports whether dir/quests/ contains at least one file,
// mirroring the "found" definition the setup wizard already uses to check
// for quest data (server/setup/wizard.go's checkQuestFiles).
// It reads the directory in small batches and stops at the first file, since
// a full quest set holds tens of thousands of entries.
func hasQuestData(dir string) bool {
	f, err := os.Open(filepath.Join(dir, "quests"))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	for {
		entries, err := f.ReadDir(64)
		for _, e := range entries {
			if !e.IsDir() {
				return true
			}
		}
		if err != nil {
			return false
		}
	}
}

type SaveDumpOptions struct {
	Enabled    bool
	RawEnabled bool
	OutputDir  string
}

// SavedataExportOptions governs the player-facing character export
// (GET /v2/characters/{id}/export) and the self-service import token
// (POST /v2/characters/{id}/import-token). Downloading gains more than the
// usual launcher window can leak, hence the dedicated rate limits.
// SessionActionsOptions controls the operator actions that change a live
// session (#53 phase 3). They are reachable through /v2/admin as well as the
// in-game commands, so each one has its own switch: an operator API key should
// not be able to teleport players on a server that never intended to allow it.
//
// The dangerous two are off by default. KeyQuest and Teleport also only ever
// reach an operator-scoped credential: see AdminMiddleware.
type SessionActionsOptions struct {
	// Enabled turns on all offline session actions (kick, stage reload,
	// courses). When false, /v2/admin/session/* answers 403 and the in-game
	// commands keep their own Commands[].Enabled switches.
	Enabled bool
	// AllowKeyQuest exposes KQF override (equivalent to the in-game `kqf set`
	// command). Off by default: it changes what the client believes about its
	// own progress, and a mistyped value can desynchronise the save.
	AllowKeyQuest bool
	// AllowTeleport exposes stage teleportation (equivalent to the in-game
	// `tele` command). Off by default, like the command itself.
	AllowTeleport bool
}

// PrometheusOptions controls the metrics endpoint (#53 phase 4).
//
// /metrics is scraped without a token because Prometheus cannot follow an OAuth
// refresh; the switch is therefore the only gate. Leave it off, or put the API
// port behind a reverse-proxy allow-list for /metrics, if it is reachable from
// outside the host.
type PrometheusOptions struct {
	Enabled bool
}

// SavedataBackupsOptions controls the durable per-character snapshots read and
// restored by the operator API (#77). They are separate from SaveDumps (a
// debugging aid written to disk) and from the three fixed recovery slots in
// savedata_backups, which exist for automatic corruption recovery.
//
// Interval is real time, not game-world clock: the Worldclock jumps with events
// and server-side time changes, so a "30 worldclock minutes" interval would be
// a few minutes one day and several hours the next.
type SavedataBackupsOptions struct {
	Enabled bool // Take snapshots at all
	// Interval between two snapshots, in Go duration form (default "3h").
	// A snapshot is only taken when the save actually changed, so this is a
	// floor on frequency, not a schedule.
	Interval string
	// MaxPerChar keeps the newest N snapshots (default 20). 0 keeps all.
	MaxPerChar int
	// MaxAgeDays drops snapshots older than this (default 30). 0 keeps all.
	// The newest snapshot is kept regardless, so a long-absent character
	// still has one copy to fall back on.
	MaxAgeDays int
}

// IntervalDuration parses Interval, falling back to 3 hours when it is empty
// or malformed. The server logs the fallback once at startup rather than
// failing: losing snapshots is bad, refusing to start over a typo is worse.
func (o SavedataBackupsOptions) IntervalDuration() time.Duration {
	if o.Interval == "" {
		return 3 * time.Hour
	}
	d, err := time.ParseDuration(o.Interval)
	if err != nil || d < 0 {
		return 3 * time.Hour
	}
	return d
}

// MaxAgeDuration converts MaxAgeDays to a duration, 0 meaning no limit.
func (o SavedataBackupsOptions) MaxAgeDuration() time.Duration {
	if o.MaxAgeDays <= 0 {
		return 0
	}
	return time.Duration(o.MaxAgeDays) * 24 * time.Hour
}

type SavedataExportOptions struct {
	Enabled         bool // Serve save exports to players at all
	TokenTTL        int  // Validity of a self-service import token, in seconds (default 3600)
	MaxExportsPerHr int  // Full exports allowed per user per hour, 0 = unlimited
	MaxTokensPerHr  int  // Import tokens issued per user per hour, 0 = unlimited
}

type ScreenshotsOptions struct {
	Enabled       bool
	Host          string // Destination for screenshots uploaded to BBS
	Port          uint32 // Port for screenshots API
	OutputDir     string
	UploadQuality int //Determines the upload quality to the server
}

// CaptureOptions controls protocol packet capture recording.
type CaptureOptions struct {
	Enabled         bool     // Enable packet capture
	OutputDir       string   // Directory for .mhfr capture files
	ExcludeOpcodes  []uint16 // Opcodes to exclude from capture (e.g., ping, nop, position)
	CaptureSign     bool     // Capture sign server sessions
	CaptureEntrance bool     // Capture entrance server sessions
	CaptureChannel  bool     // Capture channel server sessions
}

// DebugOptions holds various debug/temporary options for use while developing Erupe.
type DebugOptions struct {
	CleanDB             bool   // Automatically wipes the DB on server reset.
	MaxLauncherHR       bool   // Sets the HR returned in the launcher to HR7 so that you can join non-beginner worlds.
	LogInboundMessages  bool   // Log all messages sent to the server
	LogOutboundMessages bool   // Log all messages sent to the clients
	LogMessageData      bool   // Log all bytes transferred as a hexdump
	MaxHexdumpLength    int    // Maximum number of bytes printed when logs are enabled
	DivaOverride        int    // Diva Defense event status
	FestaOverride       int    // Hunter's Festa event status
	TournamentOverride  int    // VS Tournament event status
	DisableTokenCheck   bool   // Disables checking login token exists in the DB (security risk!)
	QuestTools          bool   // Enable various quest debug logs
	AutoQuestBackport   bool   // Automatically backport quest files
	ProxyPort           uint16 // Forces the game to connect to a channel server proxy
	CapLink             CapLinkOptions
}

type CapLinkOptions struct {
	Values []uint16
	Key    string
	Host   string
	Port   int
}

// GameplayOptions has various gameplay modifiers
type GameplayOptions struct {
	MinFeatureWeapons              int       // Minimum number of Active Feature weapons to generate daily
	MaxFeatureWeapons              int       // Maximum number of Active Feature weapons to generate daily
	MaximumNP                      int       // Maximum number of NP held by a player
	MaximumRP                      uint16    // Maximum number of RP held by a player
	RPAccrualNormalSeconds         int       // Seconds per RP without cafe course; must be positive
	RPAccrualCafeSeconds           int       // Seconds per RP with cafe course; must be positive
	MaximumFP                      uint32    // Maximum number of FP held by a player
	TreasureHuntExpiry             uint32    // Seconds until a Clan Treasure Hunt will expire
	TreasureHuntPartnyaCooldown    uint32    // Seconds until a Partnya can be assigned to another Clan Treasure Hunt
	DisableLoginBoost              bool      // Disables the Login Boost system
	DisableBoostTime               bool      // Disables the daily NetCafe Boost Time
	BoostTimeDuration              int       // Second that the NetCafe Boost Time lasts
	ClanMealDuration               int       // Second that a Clan Meal can be activated for after cooking
	ClanMemberLimits               [][]uint8 // Array of maximum Clan Members -> [Rank, Members]
	BonusQuestAllowance            uint32    // Number of Bonus Point Quests to allow daily
	DailyQuestAllowance            uint32    // Number of Daily Quests to allow daily
	LowLatencyRaviente             bool      // Toggles low latency mode for Raviente, can be network intensive
	RegularRavienteMaxPlayers      uint8
	ViolentRavienteMaxPlayers      uint8
	BerserkRavienteMaxPlayers      uint8
	ExtremeRavienteMaxPlayers      uint8
	SmallBerserkRavienteMaxPlayers uint8
	GUrgentRate                    float32 // Adjusts the rate of G Urgent quests spawning
	GCPMultiplier                  float32 // Adjusts the multiplier of GCP rewarded for quest completion
	HRPMultiplier                  float32 // Adjusts the multiplier of Hunter Rank Points rewarded for quest completion
	HRPMultiplierNC                float32 // Adjusts the multiplier of Hunter Rank Points rewarded for quest completion in a NetCafe
	SRPMultiplier                  float32 // Adjusts the multiplier of Skill Rank Points rewarded for quest completion
	SRPMultiplierNC                float32 // Adjusts the multiplier of Skill Rank Points rewarded for quest completion in a NetCafe
	GRPMultiplier                  float32 // Adjusts the multiplier of G Rank Points rewarded for quest completion
	GRPMultiplierNC                float32 // Adjusts the multiplier of G Rank Points rewarded for quest completion in a NetCafe
	GSRPMultiplier                 float32 // Adjusts the multiplier of G Skill Rank Points rewarded for quest completion
	GSRPMultiplierNC               float32 // Adjusts the multiplier of G Skill Rank Points rewarded for quest completion in a NetCafe
	ZennyMultiplier                float32 // Adjusts the multiplier of Zenny rewarded for quest completion
	ZennyMultiplierNC              float32 // Adjusts the multiplier of Zenny rewarded for quest completion in a NetCafe
	GZennyMultiplier               float32 // Adjusts the multiplier of G Zenny rewarded for quest completion
	GZennyMultiplierNC             float32 // Adjusts the multiplier of G Zenny rewarded for quest completion in a NetCafe
	MaterialMultiplier             float32 // Adjusts the multiplier of Monster Materials rewarded for quest completion
	MaterialMultiplierNC           float32 // Adjusts the multiplier of Monster Materials rewarded for quest completion in a NetCafe
	GMaterialMultiplier            float32 // Adjusts the multiplier of G Rank Monster Materials rewarded for quest completion
	GMaterialMultiplierNC          float32 // Adjusts the multiplier of G Rank Monster Materials rewarded for quest completion in a NetCafe
	ExtraCarves                    uint16  // Grant n extra chances to carve ALL carcasses
	ExtraCarvesNC                  uint16  // Grant n extra chances to carve ALL carcasses in a NetCafe
	GExtraCarves                   uint16  // Grant n extra chances to carve ALL G Rank carcasses
	GExtraCarvesNC                 uint16  // Grant n extra chances to carve ALL G Rank carcasses in a NetCafe
	DisableHunterNavi              bool    // Disables the Hunter Navi
	MezFesSoloTickets              uint32  // Number of solo tickets given weekly
	MezFesGroupTickets             uint32  // Number of group tickets given weekly
	MezFesDuration                 int     // Seconds that MezFes will last for weekly (from 12AM Mon backwards)
	MezFesSwitchMinigame           bool    // Swaps out Volpakkun Together for Tokotoko Partnya
	EnableKaijiEvent               bool    // Enables the Kaiji event in the Rasta Bar
	EnableHiganjimaEvent           bool    // Enables the Higanjima event in the Rasta Bar
	EnableNierEvent                bool    // Enables the Nier event in the Rasta Bar
	DisableRoad                    bool    // Disables the Hunting Road
	SeasonOverride                 bool    // Overrides the Quest Season with the current Mezeporta Season
}

// Discord holds the discord integration config.
type Discord struct {
	Enabled      bool
	BotToken     string
	RelayChannel DiscordRelay
	// AdminAPIKey is a scoped operator API key (erupe_…) the administration
	// slash commands use. Empty disables them. Create it with
	// `erupe-cli key create --name discord --scope read:players ...`.
	AdminAPIKey string
	// AdminAPIURL is the base URL of the operator API for those commands.
	// Empty means http://127.0.0.1:<API.Port> when the API runs in this process.
	AdminAPIURL string
	// AdminRoleIDs are Discord role IDs allowed to run the admin commands.
	// Empty means no one: the API key still applies its own scopes, but a leak
	// of the key alone is not enough to act.
	AdminRoleIDs []string
}

type DiscordRelay struct {
	Enabled          bool
	MaxMessageLength int
	RelayChannelID   string
}

// BinSync holds config for downloading quest/scenario/road JSON data from a
// remote manifest into BinPath. See server/binsync for the implementation.
type BinSync struct {
	Enabled     bool   // Whether the sync tooling/wizard step is offered at all
	ManifestURL string // HTTP(S) URL of the remote manifest.json
}

// Command is a channelserver chat command
type Command struct {
	Name        string
	Enabled     bool
	Description string
	Prefix      string
}

// Course represents a course within MHF
type Course struct {
	Name    string
	Enabled bool
}

// Database holds the postgres database config.
type Database struct {
	Host     string
	Port     int
	User     string
	Password string
	Database string
}

// Sign holds the sign server config.
type Sign struct {
	Enabled bool
	Port    int
}

// API holds server config
type API struct {
	Enabled     bool
	Port        int
	PatchServer string // Origin of the game-file tree, advertised to mhf-outpost via /v2/login
	PatchTree   PatchTree
	Banners     []APISignBanner
	Messages    []APISignMessage
	Links       []APISignLink
	LandingPage LandingPage
}

// PatchTree makes the API server host the game-file tree itself (see
// server/patchtree), so a separate web server is not needed for clients to
// sync files. When enabled and PatchServer is empty, PatchServer defaults to
// http://<Host>:<API.Port>.
type PatchTree struct {
	Enabled bool   // Serve /mhf_file.php and /mhfdat/ from Root
	Root    string // Directory holding key.txt and mhfdat/{exe,dat} (default "patch")
}

// LandingPage holds config for the browser-facing landing page at /.
type LandingPage struct {
	Enabled bool   // Toggle the landing page on/off
	Title   string // Page title (e.g. "My Frontier Server")
	Content string // Body content — supports raw HTML
}

type APISignBanner struct {
	Src  string `json:"src"`  // Displayed image URL
	Link string `json:"link"` // Link accessed on click
}

type APISignMessage struct {
	Message string `json:"message"` // Displayed message
	Date    int64  `json:"date"`    // Displayed date
	Kind    int    `json:"kind"`    // 0 for 'Default', 1 for 'New'
	Link    string `json:"link"`    // Link accessed on click
}

type APISignLink struct {
	Name string `json:"name"` // Displayed name
	Icon string `json:"icon"` // Displayed icon. It will be cast as a monochrome color as long as it is transparent.
	Link string `json:"link"` // Link accessed on click
}

type Channel struct {
	Enabled bool
}

// Entrance holds the entrance server config.
type Entrance struct {
	Enabled bool
	Port    uint16
	Entries []EntranceServerInfo
}

// EntranceServerInfo represents an entry in the serverlist.
type EntranceServerInfo struct {
	IP          string
	Type        uint8  // Server type. 0=?, 1=open, 2=cities, 3=newbie, 4=bar
	Season      uint8  // Server activity. 0 = green, 1 = orange, 2 = blue
	Recommended uint8  // Something to do with server recommendation on 0, 3, and 5.
	Name        string // Server name, 66 bytes, null terminated, encoded as CP932 (see stringsupport.UTF8ToCP932).
	Description string // Server description
	// 4096(PC, PS3/PS4)?, 8258(PC, PS3/PS4)?, 8192 == nothing?
	// THIS ONLY EXISTS IF Binary8Header.type == "SV2", NOT "SVR"!
	AllowedClientFlags uint32

	Channels []EntranceChannelInfo
}

// EntranceChannelInfo represents an entry in a server's channel list.
type EntranceChannelInfo struct {
	Port           uint16
	MaxPlayers     uint16
	CurrentPlayers uint16
	Enabled        *bool // nil defaults to true for backward compatibility
}

// IsEnabled returns whether this channel is enabled. Defaults to true if Enabled is nil.
func (c *EntranceChannelInfo) IsEnabled() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// getOutboundIP4 gets the preferred outbound ip4 of this machine
// From https://stackoverflow.com/a/37382208
func getOutboundIP4() (net.IP, error) {
	conn, err := net.Dial("udp4", "8.8.8.8:80")
	if err != nil {
		return nil, fmt.Errorf("detecting outbound IP: %w", err)
	}
	defer func() { _ = conn.Close() }()

	localAddr := conn.LocalAddr().(*net.UDPAddr)

	return localAddr.IP.To4(), nil
}

// registerDefaults sets all sane defaults via Viper so that a minimal
// config.json (just database credentials) produces a fully working server.
func registerDefaults(v *viper.Viper) {
	// Top-level settings
	v.SetDefault("Language", "jp")
	v.SetDefault("BinPath", "bin")
	v.SetDefault("ContentPath", "")
	v.SetDefault("HideLoginNotice", true)
	v.SetDefault("LoginNotices", []string{
		"<BODY><CENTER><SIZE_3><C_4>Welcome to Erupe!",
	})
	v.SetDefault("ClientMode", "ZZ")
	v.SetDefault("QuestCacheExpiry", 300)
	v.SetDefault("CommandPrefix", "!")
	v.SetDefault("AutoCreateAccount", true)
	v.SetDefault("LoopDelay", 50)
	v.SetDefault("ShutdownCountdownSeconds", 10)
	v.SetDefault("ShutdownDrainSeconds", 30)
	v.SetDefault("DefaultCourses", []uint16{1, 23, 24})
	v.SetDefault("EarthMonsters", []int32{0, 0, 0, 0})

	// SaveDumps
	v.SetDefault("SaveDumps", SaveDumpOptions{
		Enabled:   true,
		OutputDir: "save-backups",
	})

	// SavedataBackups: on by default, because a server that silently keeps no
	// history is the situation this option exists to fix. Bounded at 20
	// snapshots and 30 days per character; see #77.
	v.SetDefault("SavedataBackups", SavedataBackupsOptions{
		Enabled:    true,
		Interval:   "3h",
		MaxPerChar: 20,
		MaxAgeDays: 30,
	})

	// SavedataExport: off by default, operators opt in.
	v.SetDefault("SavedataExport", SavedataExportOptions{
		Enabled:         false,
		TokenTTL:        3600,
		MaxExportsPerHr: 6,
		MaxTokensPerHr:  6,
	})

	// Screenshots
	v.SetDefault("Screenshots", ScreenshotsOptions{
		Enabled:       true,
		Host:          "127.0.0.1",
		Port:          8080,
		OutputDir:     "screenshots",
		UploadQuality: 100,
	})

	// Capture
	v.SetDefault("Capture", CaptureOptions{
		OutputDir:       "captures",
		CaptureSign:     true,
		CaptureEntrance: true,
		CaptureChannel:  true,
	})

	// DebugOptions (dot-notation for per-field merge)
	v.SetDefault("DebugOptions.MaxHexdumpLength", 256)
	v.SetDefault("DebugOptions.DivaOverride", -1)
	v.SetDefault("DebugOptions.FestaOverride", -1)
	v.SetDefault("DebugOptions.AutoQuestBackport", true)
	v.SetDefault("DebugOptions.CapLink", CapLinkOptions{
		Values: []uint16{51728, 20000, 51729, 1, 20000},
		Port:   80,
	})

	// GameplayOptions (dot-notation — critical to avoid zeroing multipliers)
	v.SetDefault("GameplayOptions.MaxFeatureWeapons", 1)
	v.SetDefault("GameplayOptions.MaximumNP", 100000)
	v.SetDefault("GameplayOptions.MaximumRP", uint16(50000))
	v.SetDefault("GameplayOptions.RPAccrualNormalSeconds", 1800)
	v.SetDefault("GameplayOptions.RPAccrualCafeSeconds", 900)
	v.SetDefault("GameplayOptions.MaximumFP", uint32(120000))
	v.SetDefault("GameplayOptions.TreasureHuntExpiry", uint32(604800))
	v.SetDefault("GameplayOptions.BoostTimeDuration", 7200)
	v.SetDefault("GameplayOptions.ClanMealDuration", 3600)
	v.SetDefault("GameplayOptions.ClanMemberLimits", [][]uint8{{0, 30}, {3, 40}, {7, 50}, {10, 60}})
	v.SetDefault("GameplayOptions.BonusQuestAllowance", uint32(3))
	v.SetDefault("GameplayOptions.DailyQuestAllowance", uint32(1))
	v.SetDefault("GameplayOptions.RegularRavienteMaxPlayers", uint8(8))
	v.SetDefault("GameplayOptions.ViolentRavienteMaxPlayers", uint8(8))
	v.SetDefault("GameplayOptions.BerserkRavienteMaxPlayers", uint8(32))
	v.SetDefault("GameplayOptions.ExtremeRavienteMaxPlayers", uint8(32))
	v.SetDefault("GameplayOptions.SmallBerserkRavienteMaxPlayers", uint8(8))
	v.SetDefault("GameplayOptions.GUrgentRate", float64(0.10))
	// All reward multipliers default to 1.0 — without this, Go's zero value
	// (0.0) would zero out all quest rewards for minimal configs.
	for _, key := range []string{
		"GCPMultiplier", "HRPMultiplier", "HRPMultiplierNC",
		"SRPMultiplier", "SRPMultiplierNC", "GRPMultiplier", "GRPMultiplierNC",
		"GSRPMultiplier", "GSRPMultiplierNC", "ZennyMultiplier", "ZennyMultiplierNC",
		"GZennyMultiplier", "GZennyMultiplierNC", "MaterialMultiplier", "MaterialMultiplierNC",
		"GMaterialMultiplier", "GMaterialMultiplierNC",
	} {
		v.SetDefault("GameplayOptions."+key, float64(1.0))
	}
	v.SetDefault("GameplayOptions.MezFesSoloTickets", uint32(5))
	v.SetDefault("GameplayOptions.MezFesGroupTickets", uint32(1))
	v.SetDefault("GameplayOptions.MezFesDuration", 172800)

	// Discord
	v.SetDefault("Discord.RelayChannel.MaxMessageLength", 183)

	// API.PatchTree — dot-notation for the same reason as BinSync below.
	v.SetDefault("API.PatchTree.Enabled", false)
	v.SetDefault("API.PatchTree.Root", "patch")

	// BinSync — dot-notation so a user setting only BinSync.Enabled doesn't
	// zero out ManifestURL (same reasoning as DebugOptions/GameplayOptions).
	v.SetDefault("BinSync.Enabled", false)
	v.SetDefault("BinSync.ManifestURL", "")

	// Discord administration commands are off until an operator issues a key.
	v.SetDefault("Discord.AdminAPIKey", "")
	v.SetDefault("Discord.AdminAPIURL", "")
	v.SetDefault("Discord.AdminRoleIDs", []string{})

	// Metrics are off unless scraped from inside a trusted network.
	v.SetDefault("Prometheus.Enabled", false)

	// Session actions: the two risky ones stay off unless the operator says so.
	v.SetDefault("SessionActions.Enabled", true)
	v.SetDefault("SessionActions.AllowKeyQuest", false)
	v.SetDefault("SessionActions.AllowTeleport", false)

	// Commands (whole-struct default — replaced entirely if user provides any)
	v.SetDefault("Commands", []Command{
		{Name: "Help", Enabled: true, Description: "Show enabled chat commands", Prefix: "help"},
		{Name: "Rights", Enabled: false, Description: "Overwrite the Rights value on your account", Prefix: "rights"},
		{Name: "Raviente", Enabled: true, Description: "Various Raviente siege commands", Prefix: "ravi"},
		{Name: "Teleport", Enabled: false, Description: "Teleport to specified coordinates", Prefix: "tele"},
		{Name: "Reload", Enabled: true, Description: "Reload all players in your Land", Prefix: "reload"},
		{Name: "KeyQuest", Enabled: false, Description: "Overwrite your HR Key Quest progress", Prefix: "kqf"},
		{Name: "Course", Enabled: true, Description: "Toggle Courses on your account", Prefix: "course"},
		{Name: "PSN", Enabled: true, Description: "Link a PlayStation Network ID to your account", Prefix: "psn"},
		{Name: "Discord", Enabled: true, Description: "Generate a token to link your Discord account", Prefix: "discord"},
		{Name: "Ban", Enabled: false, Description: "Ban/Temp Ban a user", Prefix: "ban"},
		{Name: "Timer", Enabled: true, Description: "Toggle the Quest timer", Prefix: "timer"},
		{Name: "Playtime", Enabled: true, Description: "Show your playtime", Prefix: "playtime"},
		{Name: "Language", Enabled: true, Description: "Show or change your preferred language (en|jp|fr|es|zh)", Prefix: "lang"},
	})

	// Courses
	v.SetDefault("Courses", []Course{
		{Name: "HunterLife", Enabled: true},
		{Name: "Extra", Enabled: true},
		{Name: "Premium", Enabled: true},
		{Name: "Assist", Enabled: false},
		{Name: "N", Enabled: false},
		{Name: "Hiden", Enabled: false},
		{Name: "HunterSupport", Enabled: false},
		{Name: "NBoost", Enabled: false},
		{Name: "NetCafe", Enabled: true},
		{Name: "HLRenewing", Enabled: true},
		{Name: "EXRenewing", Enabled: true},
	})

	// Database (Password deliberately has no default)
	v.SetDefault("Database.Host", "localhost")
	v.SetDefault("Database.Port", 5432)
	v.SetDefault("Database.User", "postgres")
	v.SetDefault("Database.Database", "erupe")

	// Sign server
	v.SetDefault("Sign.Enabled", true)
	v.SetDefault("Sign.Port", 53312)

	// API server
	v.SetDefault("API.Enabled", true)
	v.SetDefault("API.Port", 8080)
	v.SetDefault("API.LandingPage", LandingPage{
		Enabled: true,
		Title:   "My Frontier Server",
		Content: "<p>Welcome! Server is running.</p>",
	})

	// Channel server
	v.SetDefault("Channel.Enabled", true)

	// Entrance server
	v.SetDefault("Entrance.Enabled", true)
	v.SetDefault("Entrance.Port", uint16(53310))
	boolTrue := true
	v.SetDefault("Entrance.Entries", []EntranceServerInfo{
		{
			Name: "Newbie", Type: 3, Recommended: 2,
			Channels: []EntranceChannelInfo{
				{Port: 54001, MaxPlayers: 100, Enabled: &boolTrue},
				{Port: 54002, MaxPlayers: 100, Enabled: &boolTrue},
			},
		},
		{
			Name: "Normal", Type: 1,
			Channels: []EntranceChannelInfo{
				{Port: 54003, MaxPlayers: 100, Enabled: &boolTrue},
				{Port: 54004, MaxPlayers: 100, Enabled: &boolTrue},
			},
		},
		{
			Name: "Cities", Type: 2,
			Channels: []EntranceChannelInfo{
				{Port: 54005, MaxPlayers: 100, Enabled: &boolTrue},
			},
		},
		{
			Name: "Tavern", Type: 4,
			Channels: []EntranceChannelInfo{
				{Port: 54006, MaxPlayers: 100, Enabled: &boolTrue},
			},
		},
		{
			Name: "Return", Type: 5,
			Channels: []EntranceChannelInfo{
				{Port: 54007, MaxPlayers: 100, Enabled: &boolTrue},
			},
		},
		{
			Name: "MezFes", Type: 6, Recommended: 6,
			Channels: []EntranceChannelInfo{
				{Port: 54008, MaxPlayers: 100, Enabled: &boolTrue},
			},
		},
	})
}

// LoadConfig loads config.{json,yaml,toml,…} from the working directory.
func LoadConfig() (*Config, error) {
	v := viper.GetViper()
	v.SetConfigName("config")
	v.AddConfigPath(".")

	registerDefaults(v)

	if err := v.ReadInConfig(); err != nil {
		return nil, err
	}
	c, err := decode(v)
	if err != nil {
		return nil, err
	}
	c.FilePath = v.ConfigFileUsed()
	if data, err := os.ReadFile(c.FilePath); err == nil {
		c.FileData = data
	}

	c.resolvedBinPath = ResolveBinPath(c.BinPath)

	c.resolvedBinPath = ResolveBinPath(c.BinPath)

	if c.Host == "" {
		ip, err := getOutboundIP4()
		if err != nil {
			return nil, fmt.Errorf("failed to detect host IP: %w", err)
		}
		c.Host = ip.To4().String()
	}

	// Hosting the game files ourselves: advertise them under this server's
	// own address unless the operator set something else (e.g. a reverse
	// proxy in front, or a separate patch server).
	if c.API.PatchTree.Enabled && c.API.PatchServer == "" {
		c.API.PatchServer = fmt.Sprintf("http://%s:%d", c.Host, c.API.Port)
	}

	return c, nil
}

// DecodeJSON decodes a config.json document the way LoadConfig decodes the
// file on disk (defaults, validation, client mode), without touching the
// global Viper instance or the network. The config editor uses it to check
// a candidate file before writing it, and to read the values it holds.
func DecodeJSON(data []byte) (*Config, error) {
	v := viper.New()
	v.SetConfigType("json")
	registerDefaults(v)
	if err := v.ReadConfig(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	return decode(v)
}

// decode unmarshals v into a Config and applies the rules that do not
// depend on the machine: option validation and client mode resolution.
func decode(v *viper.Viper) (*Config, error) {
	// Validate these new keys before weak decoding can truncate fractional values
	// or coerce strings/bools. Keep decoding of existing options unchanged.
	for _, key := range []string{"GameplayOptions.RPAccrualNormalSeconds", "GameplayOptions.RPAccrualCafeSeconds"} {
		if err := validateRPAccrualSeconds(key, v.Get(key)); err != nil {
			return nil, err
		}
	}
	c := &Config{}
	if err := v.Unmarshal(c); err != nil {
		return nil, err
	}

	for i := range versionStrings {
		if strings.ToUpper(c.ClientMode) == versionStrings[i] {
			c.RealClientMode = Mode(i + 1)
			c.ClientMode = strings.ToUpper(c.ClientMode)
			if c.RealClientMode <= G101 {
				c.ClientMode += " (Debug only)"
			}
		}
	}
	if c.RealClientMode == 0 {
		c.ClientMode = versionStrings[len(versionStrings)-1]
		c.RealClientMode = ZZ
	}

	if c.GameplayOptions.MinFeatureWeapons > c.GameplayOptions.MaxFeatureWeapons {
		c.GameplayOptions.MinFeatureWeapons = c.GameplayOptions.MaxFeatureWeapons
	}

	return c, nil
}

// Use a portable positive integer range, including on 32-bit server builds.
func validateRPAccrualSeconds(key string, value interface{}) error {
	v := reflect.ValueOf(value)
	var n float64
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n = float64(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n = float64(v.Uint())
	case reflect.Float32, reflect.Float64:
		n = v.Float()
	default:
		return fmt.Errorf("%s must be an integer number of seconds between 1 and 2147483647", key)
	}
	if math.IsNaN(n) || math.IsInf(n, 0) || n < 1 || n > math.MaxInt32 || n != math.Trunc(n) {
		return fmt.Errorf("%s must be an integer number of seconds between 1 and 2147483647", key)
	}
	return nil
}
