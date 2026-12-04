package channelserver

import (
	"sort"
	"time"

	"erupe-ce/server/gamecontrol"

	"go.uber.org/zap"
)

// Players returns a snapshot of every connected session across all channels.
func (r *LocalChannelRegistry) Players() []gamecontrol.Player {
	var players []gamecontrol.Player
	for _, c := range r.channels {
		c.Lock()
		for _, session := range c.sessions {
			p := gamecontrol.Player{
				CharID:      session.charID,
				Name:        session.Name,
				ChannelID:   c.ID,
				ChannelPort: c.Port,
				Playtime:    session.playtime,
			}
			if session.stage != nil {
				p.StageID = session.stage.id
			}
			if !session.playtimeTime.IsZero() {
				p.Playtime += uint32(time.Since(session.playtimeTime).Seconds())
			}
			players = append(players, p)
		}
		c.Unlock()
	}
	sort.Slice(players, func(i, j int) bool {
		if players[i].ChannelPort != players[j].ChannelPort {
			return players[i].ChannelPort < players[j].ChannelPort
		}
		return players[i].Name < players[j].Name
	})
	return players
}

// Raviente returns the siege state of every channel, whether or not players
// have signed up.
func (r *LocalChannelRegistry) Raviente() []gamecontrol.RavienteState {
	states := make([]gamecontrol.RavienteState, 0, len(r.channels))
	for _, c := range r.channels {
		states = append(states, c.ravienteState())
	}
	sort.Slice(states, func(i, j int) bool {
		return states[i].ChannelPort < states[j].ChannelPort
	})
	return states
}

// StartRaviente starts the Great Slaying on the channel owning channelPort. A
// zero port auto-selects the channel with the most signed-up players.
func (r *LocalChannelRegistry) StartRaviente(channelPort uint16) (gamecontrol.RavienteState, error) {
	c := r.findRavienteChannel(channelPort)
	if c == nil {
		return gamecontrol.RavienteState{}, gamecontrol.ErrChannelNotFound
	}
	return c.startRaviente()
}

// StopRaviente resets the siege state, optionally even while players are
// signed up.
func (r *LocalChannelRegistry) StopRaviente(channelPort uint16, force bool) error {
	c := r.findRavienteChannel(channelPort)
	if c == nil {
		return gamecontrol.ErrChannelNotFound
	}
	return c.stopRaviente(force)
}

// findRavienteChannel resolves a channel by port (or server ID). A zero port
// picks the channel with the most Raviente clients.
func (r *LocalChannelRegistry) findRavienteChannel(port uint16) *Server {
	if port != 0 {
		for _, c := range r.channels {
			if c.Port == port || c.ID == port {
				return c
			}
		}
		return nil
	}
	var best *Server
	bestPlayers := -1
	for _, c := range r.channels {
		if c.getRaviSemaphore() == nil {
			continue
		}
		players := c.ravientePlayers()
		if players > bestPlayers {
			best = c
			bestPlayers = players
		}
	}
	return best
}

func (s *Server) ravientePlayers() int {
	sema := s.getRaviSemaphore()
	if sema == nil {
		return 0
	}
	sema.RLock()
	defer sema.RUnlock()
	return len(sema.clients)
}

func (s *Server) ravienteState() gamecontrol.RavienteState {
	state := gamecontrol.RavienteState{
		ChannelID:   s.ID,
		ChannelPort: s.Port,
		GlobalID:    s.GlobalID,
	}
	if sema := s.getRaviSemaphore(); sema != nil {
		sema.RLock()
		state.Semaphore = sema.name
		state.Players = len(sema.clients)
		sema.RUnlock()
	}

	s.raviente.Lock()
	state.PostTime = s.raviente.register[3]
	state.StartTime = s.raviente.register[1]
	state.Started = state.StartTime != 0
	largeRaid := s.raviente.register[9] > 8
	s.raviente.Unlock()

	state.Multiplier = raviMultiplierFor(state.Players, largeRaid)
	return state
}

func (s *Server) startRaviente() (gamecontrol.RavienteState, error) {
	if s.getRaviSemaphore() == nil {
		return s.ravienteState(), gamecontrol.ErrNoPlayers
	}

	s.raviente.Lock()
	if s.raviente.register[1] != 0 {
		s.raviente.Unlock()
		return s.ravienteState(), gamecontrol.ErrAlreadyStarted
	}
	s.raviente.register[1] = s.raviente.register[3]
	postTime := s.raviente.register[3]
	startTime := s.raviente.register[1]
	s.raviente.Unlock()

	s.logger.Debug("Raviente started via API",
		zap.Uint32("post_time", postTime),
		zap.Uint32("start_time", startTime))
	s.notifyRaviente(nil)
	return s.ravienteState(), nil
}

func (s *Server) stopRaviente(force bool) error {
	if !force && s.getRaviSemaphore() != nil {
		return gamecontrol.ErrPlayersSignedUp
	}
	s.resetRavienteForced()
	return nil
}
