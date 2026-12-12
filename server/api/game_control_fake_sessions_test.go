package api

import (
	"erupe-ce/server/gamecontrol"
)

// sessionCall records one session action the fake was asked to perform.
type sessionCall struct {
	Kind    string
	CharID  uint32
	UserID  uint32
	Text    string // reason, course or stage, depending on Kind
	Enabled bool
	Port    uint16
	KQF     []byte
}

// session methods of fakeGameControl (#53 phase 3). They append to calls and
// return the configured error, so handler tests can assert both the HTTP
// response and what reached the game layer.

func (f *fakeGameControl) KickPlayer(charID uint32, reason string) error {
	f.calls = append(f.calls, sessionCall{Kind: "kick", CharID: charID, Text: reason})
	return f.kickErr
}

func (f *fakeGameControl) ReloadStage(stageID string, port uint16) (int, error) {
	f.calls = append(f.calls, sessionCall{Kind: "reload", Text: stageID, Port: port})
	return f.reloaded, f.reloadErr
}

func (f *fakeGameControl) SetCourse(userID uint32, course string, enabled bool) (gamecontrol.CourseChange, error) {
	f.calls = append(f.calls, sessionCall{Kind: "course", UserID: userID, Text: course, Enabled: enabled})
	if f.courseErr != nil {
		return gamecontrol.CourseChange{}, f.courseErr
	}
	before := uint32(12)
	after := before
	bit := courseBit(course)
	if enabled {
		after |= bit
	} else {
		after &^= bit
	}
	return gamecontrol.CourseChange{Course: course, Enabled: enabled, RightsBefore: before, RightsAfter: after}, nil
}

func (f *fakeGameControl) SetKeyQuest(charID uint32, kqf []byte) error {
	f.calls = append(f.calls, sessionCall{Kind: "keyquest", CharID: charID, KQF: append([]byte(nil), kqf...)})
	return f.keyQuestErr
}

func (f *fakeGameControl) Teleport(charID uint32, stageID string) error {
	f.calls = append(f.calls, sessionCall{Kind: "teleport", CharID: charID, Text: stageID})
	return f.teleportErr
}

// courseBit is a stand-in for the real course mask in unit tests.
func courseBit(course string) uint32 {
	switch course {
	case "NBoost":
		return 1 << 12
	case "HL":
		return 1 << 2
	default:
		return 0
	}
}
