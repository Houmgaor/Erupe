// Package gamecontrol exposes the live, in-memory state of the game servers to
// out-of-game control surfaces (the operator HTTP API today, a CLI or dashboard
// later). It deliberately deals in plain snapshots so callers do not need to
// import channelserver or hold any of its locks.
package gamecontrol

import "errors"

var (
	// ErrChannelNotFound is returned when the requested channel does not exist.
	ErrChannelNotFound = errors.New("channel not found")
	// ErrNoPlayers is returned when no player has signed up for Raviente.
	ErrNoPlayers = errors.New("no players have joined the Great Slaying")
	// ErrAlreadyStarted is returned when the Great Slaying is already running.
	ErrAlreadyStarted = errors.New("the Great Slaying has already started")
	// ErrPlayersSignedUp is returned when a non-forced reset is attempted while
	// players are still registered in a Raviente semaphore.
	ErrPlayersSignedUp = errors.New("players are still signed up for the Great Slaying")

	// ErrPlayerNotFound is returned when no connected session has that char ID.
	ErrPlayerNotFound = errors.New("player is not connected")
	// ErrUnknownCourse is returned when a course name matches neither an alias
	// nor a slot number.
	ErrUnknownCourse = errors.New("unknown course")
	// ErrCourseDisabled is returned when the course exists but the operator has
	// not enabled it in the server configuration.
	ErrCourseDisabled = errors.New("course is disabled on this server")
	// ErrStageNotFound is returned when no stage matches the requested id.
	ErrStageNotFound = errors.New("stage not found")
	// ErrTeleportDisabled is returned when teleportation is switched off.
	ErrTeleportDisabled = errors.New("teleport is disabled by server configuration")
	// ErrKeyQuestDisabled is returned when the key quest override is switched off.
	ErrKeyQuestDisabled = errors.New("key quest override is disabled by server configuration")
	// ErrKeyQuestUnsupported is returned for client versions older than G10,
	// which do not carry a key quest in the save.
	ErrKeyQuestUnsupported = errors.New("key quest override needs MHFG10 or later")
	// ErrInvalidKQF is returned when the key quest is not 16 bytes.
	ErrInvalidKQF = errors.New("key quest must be 16 bytes")
)

// Player is a snapshot of an in-game session.
type Player struct {
	CharID      uint32 `json:"charId"`
	Name        string `json:"name"`
	StageID     string `json:"stageId,omitempty"`
	ChannelID   uint16 `json:"channelId"`
	ChannelPort uint16 `json:"channelPort"`
	Playtime    uint32 `json:"playtime"`
}

// RavienteState is a snapshot of one channel's Raviente siege state.
type RavienteState struct {
	ChannelID   uint16  `json:"channelId"`
	ChannelPort uint16  `json:"channelPort"`
	GlobalID    string  `json:"globalId,omitempty"`
	Semaphore   string  `json:"semaphore,omitempty"`
	Players     int     `json:"players"`
	Started     bool    `json:"started"`
	Multiplier  float64 `json:"multiplier"`
	PostTime    uint32  `json:"postTime"`
	StartTime   uint32  `json:"startTime"`
}

// Control is implemented by the in-process channel registry. A nil Control
// means the API is running without channels (or with a remote registry that
// does not expose live state yet).
type Control interface {
	// Players returns a snapshot of every connected session.
	Players() []Player
	// Raviente returns one state per channel.
	Raviente() []RavienteState
	// StartRaviente starts the Great Slaying on the channel owning channelPort.
	// A zero port auto-selects the channel with a Raviente semaphore.
	StartRaviente(channelPort uint16) (RavienteState, error)
	// StopRaviente resets the Great Slaying state. When force is false it
	// refuses to reset while players are signed up.
	StopRaviente(channelPort uint16, force bool) error

	// KickPlayer closes a player's connection. The player sees a disconnect
	// and can reconnect; nothing is persisted. A zero reason uses a generic
	// message.
	KickPlayer(charID uint32, reason string) error
	// ReloadStage re-sends every other object and player in the caller's stage
	// to each session there, which fixes the "invisible player" state that
	// follows a stuck load. Scope is one stage; a zero port means every
	// channel.
	ReloadStage(stageID string, channelPort uint16) (int, error)
	// SetCourse enables or disables one subscription course on an account,
	// through the mhfcourse mapping rather than a raw rights mask. It applies
	// to the account, so it survives a reconnect.
	SetCourse(userID uint32, course string, enabled bool) (CourseChange, error)
	// SetKeyQuest overrides the key quest a character enters G10+ stages with.
	// High risk: it changes what the client believes about its own progress.
	SetKeyQuest(charID uint32, kqf []byte) error
	// Teleport moves a player to a stage by teleport map file name (for
	// example "hs_l0u1"), not by walking. Disabled unless the operator enables
	// it; see TeleportEnabled.
	Teleport(charID uint32, stageID string) error
}

// CourseChange is what SetCourse did, for the audit trail.
type CourseChange struct {
	Course  string `json:"course"`
	Enabled bool   `json:"enabled"`
	// RightsBefore and RightsAfter are the account's raw rights masks, for
	// the log only: the CLI and API speak course names.
	RightsBefore uint32 `json:"rightsBefore"`
	RightsAfter  uint32 `json:"rightsAfter"`
}
