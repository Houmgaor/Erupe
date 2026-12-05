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
}
