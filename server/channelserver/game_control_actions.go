package channelserver

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/mhfcourse"
	cfg "erupe-ce/config"
	"erupe-ce/network"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/gamecontrol"

	"go.uber.org/zap"
)

// Session actions reachable from the operator API (#53 phase 3). They are the
// live equivalent of the in-game commands: kick has none, stage reload is
// !reload, course is !course, key quest is !kqf set and teleport is !tele.
//
// Every method runs on the channel service's goroutine-owned state under the
// server lock, and reports errors with the sentinels in package gamecontrol so
// the HTTP layer can map them to status codes.

// findPlayerSession returns the session with charID, and its channel.
func (r *LocalChannelRegistry) findPlayerSession(charID uint32) (*Session, *Server) {
	for _, c := range r.channels {
		c.Lock()
		for _, session := range c.sessions {
			if session.charID == charID {
				c.Unlock()
				return session, c
			}
		}
		c.Unlock()
	}
	return nil, nil
}

// KickPlayer closes a player's connection.
//
// This is a plain disconnect, not a ban: nothing is written to the database,
// the player can reconnect immediately. The optional reason is kept for the
// audit trail and the log only; the client is not sent a message, because the
// disconnect packet shape varies across the 40 client versions and a wrong one
// softlocks rather than disconnects.
func (r *LocalChannelRegistry) KickPlayer(charID uint32, reason string) error {
	session, channel := r.findPlayerSession(charID)
	if session == nil {
		return gamecontrol.ErrPlayerNotFound
	}
	channel.logger.Info("Operator kicked player",
		zap.Uint32("charID", charID), zap.String("name", session.Name), zap.String("reason", reason))
	// Closing the raw connection is what the registry already does on
	// shutdown; the session's own loop notices and cleans up.
	return session.rawConn.Close()
}

// ReloadStage re-sends every other object and player to each session in a
// stage.
//
// It is the operator-side form of !reload, lifted out of the chat handler: the
// in-game command acts on the caller's own view, whereas this acts on the
// stage. A zero channelPort visits every channel. It returns the number of
// sessions reloaded.
func (r *LocalChannelRegistry) ReloadStage(stageID string, channelPort uint16) (int, error) {
	reloaded := 0
	found := false
	for _, c := range r.channels {
		if channelPort != 0 && c.Port != channelPort {
			continue
		}
		c.Lock()
		stage := c.findStageByID(stageID)
		if stage == nil {
			c.Unlock()
			continue
		}
		found = true
		for _, session := range c.sessions {
			if session.stage != stage {
				continue
			}
			reloadStageFor(session)
			reloaded++
		}
		c.Unlock()
	}
	if !found {
		return 0, gamecontrol.ErrStageNotFound
	}
	if reloaded == 0 {
		// The stage exists but nobody is in it: not an error, just nothing to do.
		return 0, nil
	}
	return reloaded, nil
}

// findStageByID looks a stage up by its local id. Callers hold c.Lock.
func (c *Server) findStageByID(stageID string) *Stage {
	var found *Stage
	c.stages.Range(func(_ string, st *Stage) bool {
		if st.id == stageID {
			found = st
			return false
		}
		return true
	})
	return found
}

// reloadStageFor sends session the delete/reinsert/duplicate burst that makes
// its client re-create every other player and object in the stage.
//
// This is the same sequence the !reload chat command always sent, moved here
// so both paths share one implementation. The caller must hold the channel
// lock, as the object and session walks are not safe otherwise.
func reloadStageFor(s *Session) {
	if s.stage == nil {
		return
	}
	sendServerChatMessage(s, s.I18n().commands.reload)

	var pkt mhfpacket.MHFPacket
	deleteNotif := byteframe.NewByteFrame()
	for _, object := range s.stage.objects {
		if object.ownerCharID == s.charID {
			continue
		}
		pkt = &mhfpacket.MsgSysDeleteObject{ObjID: object.id}
		deleteNotif.WriteUint16(uint16(pkt.Opcode()))
		_ = pkt.Build(deleteNotif, s.clientContext)
	}
	for _, session := range s.server.sessions {
		if s == session {
			continue
		}
		pkt = &mhfpacket.MsgSysDeleteUser{CharID: session.charID}
		deleteNotif.WriteUint16(uint16(pkt.Opcode()))
		_ = pkt.Build(deleteNotif, s.clientContext)
	}
	deleteNotif.WriteUint16(uint16(network.MSG_SYS_END))
	s.QueueSendNonBlocking(deleteNotif.Data())

	// The client needs a moment to drop the objects before they reappear.
	// This is the pause the chat command has always had.
	time.Sleep(500 * time.Millisecond)

	reloadNotif := byteframe.NewByteFrame()
	for _, session := range s.server.sessions {
		if s == session {
			continue
		}
		pkt = &mhfpacket.MsgSysInsertUser{CharID: session.charID}
		reloadNotif.WriteUint16(uint16(pkt.Opcode()))
		_ = pkt.Build(reloadNotif, s.clientContext)
		for i := 0; i < 3; i++ {
			pkt = &mhfpacket.MsgSysNotifyUserBinary{CharID: session.charID, BinaryType: uint8(i + 1)}
			reloadNotif.WriteUint16(uint16(pkt.Opcode()))
			_ = pkt.Build(reloadNotif, s.clientContext)
		}
	}
	for _, obj := range s.stage.objects {
		if obj.ownerCharID == s.charID {
			continue
		}
		pkt = &mhfpacket.MsgSysDuplicateObject{
			ObjID:       obj.id,
			X:           obj.x,
			Y:           obj.y,
			Z:           obj.z,
			Unk0:        0,
			OwnerCharID: obj.ownerCharID,
		}
		reloadNotif.WriteUint16(uint16(pkt.Opcode()))
		_ = pkt.Build(reloadNotif, s.clientContext)
	}
	reloadNotif.WriteUint16(uint16(network.MSG_SYS_END))
	s.QueueSendNonBlocking(reloadNotif.Data())
}

// SetCourse toggles one subscription course on an account.
//
// It works through the mhfcourse mapping, not a raw rights mask: the caller
// names "HL" or "NBoost", and the bit is computed here. The change is persisted
// on the account (so it survives a reconnect), and pushed to the live session
// if one exists.
func (r *LocalChannelRegistry) SetCourse(userID uint32, courseName string, enabled bool) (gamecontrol.CourseChange, error) {
	course, ok := resolveCourse(courseName)
	if !ok {
		return gamecontrol.CourseChange{}, gamecontrol.ErrUnknownCourse
	}
	// Find a channel with a user repository; any channel works, they all
	// share the database.
	var repo userRepoForCourses
	var live *Session
	for _, c := range r.channels {
		if c.userRepo != nil && repo == nil {
			repo = c.userRepo
		}
		c.Lock()
		for _, session := range c.sessions {
			if session.userID == userID {
				live = session
				break
			}
		}
		c.Unlock()
	}
	if repo == nil {
		return gamecontrol.CourseChange{}, fmt.Errorf("no user repository available")
	}

	// Refuse a course the operator has not enabled server-wide, matching the
	// in-game !course command's check.
	if live != nil && !courseEnabledInConfig(live.server.erupeConfig, course) {
		return gamecontrol.CourseChange{}, gamecontrol.ErrCourseDisabled
	}

	before, err := repo.GetRights(userID)
	if err != nil {
		return gamecontrol.CourseChange{}, fmt.Errorf("reading rights: %w", err)
	}
	after := before
	bit := course.Value()
	if enabled {
		after |= bit
	} else {
		after &^= bit
	}
	if after != before {
		if err := repo.SetRights(userID, after); err != nil {
			return gamecontrol.CourseChange{}, fmt.Errorf("writing rights: %w", err)
		}
	}
	// Push the new rights to the live session so the client unlocks (or
	// relocks) the course without a relog.
	if live != nil {
		updateRights(live)
	}

	name := courseName
	if len(course.Aliases()) > 0 {
		name = course.Aliases()[0]
	}
	return gamecontrol.CourseChange{
		Course:       name,
		Enabled:      enabled,
		RightsBefore: before,
		RightsAfter:  after,
	}, nil
}

// userRepoForCourses narrows the user repository to the two calls courses need,
// so the test doubles stay small.
type userRepoForCourses interface {
	GetRights(userID uint32) (uint32, error)
	SetRights(userID uint32, rights uint32) error
}

// resolveCourse matches a name against the course aliases, case-insensitively,
// or against a numeric slot.
func resolveCourse(name string) (mhfcourse.Course, bool) {
	name = strings.TrimSpace(name)
	for _, course := range mhfcourse.Courses() {
		for _, alias := range course.Aliases() {
			if strings.EqualFold(name, alias) {
				return course, true
			}
		}
	}
	if id, err := strconv.ParseUint(name, 10, 16); err == nil && id < 32 {
		return mhfcourse.Course{ID: uint16(id)}, true
	}
	return mhfcourse.Course{}, false
}

// courseEnabledInConfig reports whether the operator allowed the course,
// matching the check the in-game command does.
// A numeric slot with no alias (13-19, 0, 30, 31) cannot be named in the
// config, so it is never enabled.
func courseEnabledInConfig(c *cfg.Config, course mhfcourse.Course) bool {
	aliases := course.Aliases()
	if len(aliases) == 0 {
		return false
	}
	for _, allowed := range c.Courses {
		if !allowed.Enabled {
			continue
		}
		if strings.EqualFold(allowed.Name, aliases[0]) {
			return true
		}
	}
	return false
}

// SetKeyQuest overrides a character's key quest.
//
// Gated by SessionActions.AllowKeyQuest: it changes what the client believes
// about its own progress, and a wrong 16-byte value can desynchronise the save.
// Only the in-memory session is changed here; the override is written to the
// save the next time the character data is saved, exactly like !kqf set.
func (r *LocalChannelRegistry) SetKeyQuest(charID uint32, kqf []byte) error {
	if len(kqf) != 16 {
		return gamecontrol.ErrInvalidKQF
	}
	session, channel := r.findPlayerSession(charID)
	if session == nil {
		return gamecontrol.ErrPlayerNotFound
	}
	if !channel.erupeConfig.SessionActions.AllowKeyQuest {
		return gamecontrol.ErrKeyQuestDisabled
	}
	if channel.erupeConfig.RealClientMode < cfg.G10 {
		return gamecontrol.ErrKeyQuestUnsupported
	}
	session.kqf = append([]byte(nil), kqf...)
	session.kqfOverride = true
	channel.logger.Info("Operator set key quest",
		zap.Uint32("charID", charID), zap.String("name", session.Name), zap.String("kqf", fmt.Sprintf("%x", kqf)))
	return nil
}

// Teleport moves a player to a stage by its id.
//
// Gated by SessionActions.AllowTeleport: it is the in-game `tele` command's
// server-side equivalent, and it is off by default like that command.
//
// It reuses doStageTransfer, the same primitive the client's own
// MSG_SYS_MOVE_STAGE goes through, so the stage bookkeeping (clients map,
// reservation removal, the save point, the full-stage check) is identical to a
// normal transition. A stage that does not exist yet is an error rather than a
// silent creation: teleporting into an empty unhosted stage leaves the player
// in a lobby with no host, which is almost never what was meant.
func (r *LocalChannelRegistry) Teleport(charID uint32, stageID string) error {
	session, channel := r.findPlayerSession(charID)
	if session == nil {
		return gamecontrol.ErrPlayerNotFound
	}
	if !channel.erupeConfig.SessionActions.AllowTeleport {
		return gamecontrol.ErrTeleportDisabled
	}
	if channel.findStageByID(stageID) == nil {
		return gamecontrol.ErrStageNotFound
	}
	channel.logger.Info("Operator teleported player",
		zap.Uint32("charID", charID), zap.String("name", session.Name), zap.String("stage", stageID))
	doStageTransfer(session, 0, stageID)
	return nil
}
