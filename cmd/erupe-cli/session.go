package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

// Session actions (#53 phase 3): the live-player mirror of the in-game
// commands, plus kick, which has none.

func cmdKick(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("kick", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	reason := fs.String("reason", "", "why the player is being disconnected (logged and audited only)")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	charID, ok := singleCharID(fs, stderr, "kick")
	if !ok {
		return 2
	}
	body := map[string]string{}
	if *reason != "" {
		body["reason"] = *reason
	}
	if _, err := g.client().request(http.MethodPost,
		fmt.Sprintf("/v2/admin/players/%d/kick", charID), body, nil); err != nil {
		writef(stderr, "kick: %v\n", err)
		return 1
	}
	writef(stdout, "Kicked character %d. This is a disconnect, not a ban: they can reconnect.\n", charID)
	return 0
}

func cmdReloadStage(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reload-stage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	channel := fs.Uint("channel", 0, "channel port (0 = the first channel containing a stage with that id)")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		writeln(stderr, "reload-stage: expected one stage id, e.g. hs_l0u1")
		return 2
	}
	stageID := fs.Arg(0)
	var resp struct {
		Sessions int `json:"sessions"`
	}
	raw, err := g.client().request(http.MethodPost,
		fmt.Sprintf("/v2/admin/channels/%d/reload", *channel),
		map[string]string{"stageId": stageID}, &resp)
	if err != nil {
		writef(stderr, "reload-stage: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	writef(stdout, "Reloaded %d session(s) in stage %s.\n", resp.Sessions, stageID)
	return 0
}

func cmdCourse(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("course", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	name := fs.String("name", "", "course alias, e.g. HL, EX, NBoost, Rasta")
	off := fs.Bool("off", false, "disable the course instead of enabling it")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	userID, ok := singleUserID(fs, stderr, "course")
	if !ok {
		return 2
	}
	body := map[string]interface{}{"enabled": !*off}
	if *name != "" {
		body["course"] = *name
	}
	raw, err := g.client().request(http.MethodPost,
		fmt.Sprintf("/v2/admin/users/%d/courses", userID), body, nil)
	if err != nil {
		writef(stderr, "course: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	var change struct {
		Course      string `json:"course"`
		Enabled     bool   `json:"enabled"`
		RightsAfter uint32 `json:"rightsAfter"`
	}
	if err := json.Unmarshal(raw, &change); err != nil {
		writeln(stdout, string(raw))
		return 0
	}
	state := "disabled"
	if change.Enabled {
		state = "enabled"
	}
	writef(stdout, "Course %s %s for user %d (rights now %d).\n", change.Course, state, userID, change.RightsAfter)
	return 0
}

func cmdKeyQuest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keyquest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	kqf := fs.String("kqf", "", "16 bytes, 32 hex characters")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	charID, ok := singleCharID(fs, stderr, "keyquest")
	if !ok {
		return 2
	}
	if len(*kqf) != 32 {
		writeln(stderr, "keyquest: --kqf needs exactly 32 hex characters (16 bytes)")
		return 2
	}
	if _, err := g.client().request(http.MethodPut,
		fmt.Sprintf("/v2/admin/characters/%d/keyquest", charID), map[string]string{"kqf": *kqf}, nil); err != nil {
		writef(stderr, "keyquest: %v\n", err)
		return 1
	}
	writef(stdout, "Key quest set for character %d when they next switch world.\n", charID)
	return 0
}

func cmdTeleport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("teleport", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	stage := fs.String("stage", "", "target stage id, e.g. hs_l0u1")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	charID, ok := singleCharID(fs, stderr, "teleport")
	if !ok {
		return 2
	}
	if *stage == "" {
		writeln(stderr, "teleport: --stage is required (it is disabled by default; see SessionActions.AllowTeleport)")
		return 2
	}
	if _, err := g.client().request(http.MethodPost,
		fmt.Sprintf("/v2/admin/players/%d/teleport", charID), map[string]string{"stageId": *stage}, nil); err != nil {
		writef(stderr, "teleport: %v\n", err)
		return 1
	}
	writef(stdout, "Teleported character %d to %s.\n", charID, *stage)
	return 0
}

// singleCharID parses the one positional character id.
func singleCharID(fs *flag.FlagSet, stderr io.Writer, cmd string) (uint32, bool) {
	if fs.NArg() != 1 {
		writef(stderr, "%s: expected exactly one character id\n", cmd)
		return 0, false
	}
	id, err := strconv.ParseUint(fs.Arg(0), 10, 32)
	if err != nil || id == 0 {
		writef(stderr, "%s: %q is not a character id\n", cmd, fs.Arg(0))
		return 0, false
	}
	return uint32(id), true
}
