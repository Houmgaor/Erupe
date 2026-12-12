package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"
)

// erupe-cli snapshots: the operator side of durable per-character savedata
// snapshots (#77). Taking one is the server's job, tied to a real save; these
// commands list, download and restore what it kept.

func cmdSnapshots(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writef(stderr, "snapshots: name list, get or restore\n")
		return 2
	}
	switch args[0] {
	case "list":
		return snapshotsList(args[1:], stdout, stderr)
	case "get":
		return snapshotsGet(args[1:], stdout, stderr)
	case "restore":
		return snapshotsRestore(args[1:], stdout, stderr)
	default:
		writef(stderr, "snapshots: unknown subcommand %q (list, get, restore)\n", args[0])
		return 2
	}
}

func parseSnapshotCharID(args []string, stderr io.Writer, usage string) (uint32, []string, bool) {
	if len(args) == 0 {
		writef(stderr, "%s\n", usage)
		return 0, nil, false
	}
	id, err := strconv.ParseUint(args[0], 10, 32)
	if err != nil || id == 0 {
		writef(stderr, "snapshots: %q is not a character id\n", args[0])
		return 0, nil, false
	}
	return uint32(id), args[1:], true
}

func snapshotsList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshots list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	charID, rest, ok := parseSnapshotCharID(args, stderr, "snapshots list <charID>")
	if !ok {
		return 2
	}
	if err := parseSubFlags(fs, rest); err != nil {
		return 2
	}
	var resp struct {
		CharID    uint32 `json:"charId"`
		Snapshots []struct {
			ID       int64     `json:"id"`
			TakenAt  time.Time `json:"takenAt"`
			Size     int       `json:"size"`
			HR       uint16    `json:"hr"`
			GR       uint16    `json:"gr"`
			HasHouse bool      `json:"hasHouse"`
		} `json:"snapshots"`
	}
	raw, err := g.client().request(http.MethodGet,
		fmt.Sprintf("/v2/admin/characters/%d/snapshots", charID), nil, &resp)
	if err != nil {
		writef(stderr, "snapshots: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	if len(resp.Snapshots) == 0 {
		writef(stdout, "No snapshots for character %d (none taken yet, or all pruned).\n", charID)
		return 0
	}
	writef(stdout, "%-6s %-20s %-9s %-7s %s\n", "ID", "TAKEN", "SIZE", "HR/GR", "HOUSE")
	for _, s := range resp.Snapshots {
		house := "no"
		if s.HasHouse {
			house = "yes"
		}
		writef(stdout, "%-6d %-20s %-9s %-7s %s\n",
			s.ID, s.TakenAt.Local().Format("2006-01-02 15:04:05"),
			humanBytes(s.Size), fmt.Sprintf("%d/%d", s.HR, s.GR), house)
	}
	return 0
}

func snapshotsGet(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshots get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	charID, rest, ok := parseSnapshotCharID(args, stderr, "snapshots get <charID> <snapshotID> [-o FILE]")
	if !ok {
		return 2
	}
	out := fs.String("o", "", "write the blob to FILE instead of stdout")
	if len(rest) == 0 {
		writef(stderr, "snapshots get <charID> <snapshotID> [-o FILE]\n")
		return 2
	}
	snapshotID, err := strconv.ParseInt(rest[0], 10, 64)
	if err != nil || snapshotID <= 0 {
		writef(stderr, "snapshots: %q is not a snapshot id\n", rest[0])
		return 2
	}
	if err := parseSubFlags(fs, rest[1:]); err != nil {
		return 2
	}

	// No `out`: the response is the raw blob, not JSON.
	blob, err := g.client().request(http.MethodGet,
		fmt.Sprintf("/v2/admin/characters/%d/snapshots/%d", charID, snapshotID), nil, nil)
	if err != nil {
		writef(stderr, "snapshots: %v\n", err)
		return 1
	}
	if *out == "" {
		// Raw bytes: this is the compressed save, meaningful to a tool, not a
		// terminal. Redirecting to a file is the normal use.
		_, _ = stdout.Write(blob)
		return 0
	}
	if err := os.WriteFile(*out, blob, 0o600); err != nil {
		writef(stderr, "snapshots: %v\n", err)
		return 1
	}
	writef(stderr, "Wrote %s to %s\n", humanBytes(len(blob)), *out)
	return 0
}

func snapshotsRestore(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshots restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	charID, rest, ok := parseSnapshotCharID(args, stderr,
		"snapshots restore <charID> <snapshotID> [--yes]")
	if !ok {
		return 2
	}
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	if len(rest) == 0 {
		writef(stderr, "snapshots restore <charID> <snapshotID> [--yes]\n")
		return 2
	}
	snapshotID, err := strconv.ParseInt(rest[0], 10, 64)
	if err != nil || snapshotID <= 0 {
		writef(stderr, "snapshots: %q is not a snapshot id\n", rest[0])
		return 2
	}
	if err := parseSubFlags(fs, rest[1:]); err != nil {
		return 2
	}
	// Restoring rewrites a player's save. The server captures the state it
	// replaces, so the move is reversible, but it must not happen by a typo
	// in a script loop either.
	if !*yes {
		writef(stderr, "This overwrites the current save of character %d with snapshot %d.\n"+
			"The character must be logged out. The replaced state is captured first.\n"+
			"Re-run with --yes to proceed.\n", charID, snapshotID)
		return 2
	}

	var resp struct {
		RestoredFrom int64     `json:"restoredFrom"`
		TakenAt      time.Time `json:"takenAt"`
		Undo         string    `json:"undo"`
	}
	raw, err := g.client().request(http.MethodPost,
		fmt.Sprintf("/v2/admin/characters/%d/snapshots/%d/restore", charID, snapshotID), nil, &resp)
	if err != nil {
		writef(stderr, "snapshots: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	writef(stdout, "Character %d restored from snapshot %d (taken %s).\n",
		charID, resp.RestoredFrom, resp.TakenAt.Local().Format("2006-01-02 15:04:05"))
	if resp.Undo != "" {
		writeln(stdout, resp.Undo)
	}
	return 0
}

// humanBytes renders a size for the listing.
func humanBytes(n int) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := int64(n) / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
