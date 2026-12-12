package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
)

// Operator commands with full parity over /v2/admin. Every one is a thin HTTP
// client: no SQL, and no game protocol.

func cmdBan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ban", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	expires := fs.String("expires", "", "optional RFC 3339 expiry; omit for a permanent ban")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	id, ok := singleUserID(fs, stderr, "ban")
	if !ok {
		return 2
	}
	body := map[string]interface{}{}
	if *expires != "" {
		body["expires"] = *expires
	}
	if _, err := g.client().request(http.MethodPost, fmt.Sprintf("/v2/admin/users/%d/ban", id), body, nil); err != nil {
		writef(stderr, "ban: %v\n", err)
		return 1
	}
	writef(stdout, "User %d banned.\n", id)
	return 0
}

func cmdUnban(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("unban", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	id, ok := singleUserID(fs, stderr, "unban")
	if !ok {
		return 2
	}
	if _, err := g.client().request(http.MethodDelete, fmt.Sprintf("/v2/admin/users/%d/ban", id), nil, nil); err != nil {
		writef(stderr, "unban: %v\n", err)
		return 1
	}
	writef(stdout, "User %d unbanned.\n", id)
	return 0
}

func cmdOp(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("op", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		writeln(stderr, "op: expected <userID> on|off")
		return 2
	}
	id, err := strconv.Atoi(fs.Arg(0))
	if err != nil {
		writef(stderr, "op: %q is not a user id\n", fs.Arg(0))
		return 2
	}
	var on bool
	switch fs.Arg(1) {
	case "on", "true":
		on = true
	case "off", "false":
		on = false
	default:
		writef(stderr, "op: expected on or off, got %q\n", fs.Arg(1))
		return 2
	}
	if _, err := g.client().request(http.MethodPatch, fmt.Sprintf("/v2/admin/users/%d", id), map[string]bool{"op": on}, nil); err != nil {
		writef(stderr, "op: %v\n", err)
		return 1
	}
	state := "revoked"
	if on {
		state = "granted"
	}
	writef(stdout, "Operator rights %s for user %d.\n", state, id)
	return 0
}

func cmdRights(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("rights", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	if fs.NArg() != 2 {
		writeln(stderr, "rights: expected <userID> <mask>")
		return 2
	}
	id, err := strconv.Atoi(fs.Arg(0))
	if err != nil {
		writef(stderr, "rights: %q is not a user id\n", fs.Arg(0))
		return 2
	}
	mask, err := strconv.ParseUint(fs.Arg(1), 10, 32)
	if err != nil {
		writef(stderr, "rights: %q is not a rights mask\n", fs.Arg(1))
		return 2
	}
	if _, err := g.client().request(http.MethodPatch, fmt.Sprintf("/v2/admin/users/%d", id), map[string]uint32{"rights": uint32(mask)}, nil); err != nil {
		writef(stderr, "rights: %v\n", err)
		return 1
	}
	writef(stdout, "Rights for user %d set to %d.\n", id, mask)
	return 0
}

func cmdUsers(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("users", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	query := fs.String("q", "", "substring of the username")
	limit := fs.Int("limit", 50, "maximum rows")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	client := g.client()
	path := fmt.Sprintf("/v2/admin/users?q=%s&limit=%d", url.QueryEscape(*query), *limit)
	var resp struct {
		Users []struct {
			ID        uint32 `json:"id"`
			Username  string `json:"username"`
			Rights    uint32 `json:"rights"`
			Op        bool   `json:"op"`
			Banned    bool   `json:"banned"`
			LastLogin string `json:"lastLogin"`
		} `json:"users"`
	}
	raw, err := client.request(http.MethodGet, path, nil, &resp)
	if err != nil {
		writef(stderr, "users: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	if len(resp.Users) == 0 {
		writeln(stdout, "No users matched.")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	writeln(tw, "ID\tUSERNAME\tRIGHTS\tOP\tBANNED\tLAST LOGIN")
	for _, u := range resp.Users {
		writef(tw, "%d\t%s\t%d\t%v\t%v\t%s\n", u.ID, u.Username, u.Rights, u.Op, u.Banned, orDash(shortTime(u.LastLogin)))
	}
	_ = tw.Flush()
	return 0
}

func cmdNotice(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeln(stderr, "notice: expected list, add or delete")
		return 2
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("notice list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		all := fs.Bool("all", false, "include expired notices")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		path := "/v2/admin/notices"
		if *all {
			path += "?all=1"
		}
		var resp struct {
			Notices []struct {
				ID        int    `json:"id"`
				Body      string `json:"body"`
				CreatedAt string `json:"createdAt"`
				ExpiresAt string `json:"expiresAt"`
			} `json:"notices"`
		}
		raw, err := g.client().request(http.MethodGet, path, nil, &resp)
		if err != nil {
			writef(stderr, "notice list: %v\n", err)
			return 1
		}
		if g.json {
			writeln(stdout, string(raw))
			return 0
		}
		if len(resp.Notices) == 0 {
			writeln(stdout, "No notices.")
			return 0
		}
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		writeln(tw, "ID\tBODY\tCREATED\tEXPIRES")
		for _, n := range resp.Notices {
			writef(tw, "%d\t%s\t%s\t%s\n", n.ID, truncate(n.Body, 60), shortTime(n.CreatedAt), orDash(shortTime(n.ExpiresAt)))
		}
		_ = tw.Flush()
		return 0
	case "add":
		fs := flag.NewFlagSet("notice add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		expires := fs.String("expires", "", "optional RFC 3339 expiry")
		body := fs.String("body", "", "notice text")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		text := *body
		if text == "" && fs.NArg() > 0 {
			text = strings.Join(fs.Args(), " ")
		}
		if text == "" {
			writeln(stderr, "notice add: --body or a quoted message is required")
			return 2
		}
		payload := map[string]interface{}{"body": text}
		if *expires != "" {
			payload["expires"] = *expires
		}
		var created struct {
			ID int `json:"id"`
		}
		if _, err := g.client().request(http.MethodPost, "/v2/admin/notices", payload, &created); err != nil {
			writef(stderr, "notice add: %v\n", err)
			return 1
		}
		writef(stdout, "Notice %d created.\n", created.ID)
		return 0
	case "delete":
		return deleteByID(args[1:], stdout, stderr, "notice delete", "/v2/admin/notices/")
	default:
		writef(stderr, "notice: unknown subcommand %q\n", args[0])
		return 2
	}
}

func cmdDistribution(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeln(stderr, "distribution: expected list, get, add or delete")
		return 2
	}
	switch args[0] {
	case "list", "get":
		fs := flag.NewFlagSet("distribution list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		path := "/v2/admin/distributions"
		if args[0] == "get" {
			id, ok := singleID(fs, stderr, "distribution get")
			if !ok {
				return 2
			}
			path = fmt.Sprintf("/v2/admin/distributions/%d", id)
		}
		raw, err := g.client().request(http.MethodGet, path, nil, nil)
		if err != nil {
			writef(stderr, "distribution: %v\n", err)
			return 1
		}
		writeln(stdout, string(raw))
		return 0
	case "delete":
		return deleteByID(args[1:], stdout, stderr, "distribution delete", "/v2/admin/distributions/")
	case "add":
		fs := flag.NewFlagSet("distribution add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		items := fs.String("items", "", "comma-separated itemId:quantity pairs, e.g. 123:1,456:2")
		name := fs.String("name", "GM Gift!", "event name")
		description := fs.String("description", "", "description (default: the game's gift message)")
		times := fs.Int("times", 1, "how many times the gift can be claimed")
		deadline := fs.String("deadline", "", "optional RFC 3339 deadline")
		charID := fs.Uint("character", 0, "restrict to one character ID (0 = every character)")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		parsed, err := parseItems(*items)
		if err != nil {
			writef(stderr, "distribution add: %v\n", err)
			return 2
		}
		body := map[string]interface{}{
			"eventName":       *name,
			"timesAcceptable": *times,
			"items":           parsed,
		}
		if *description != "" {
			body["description"] = *description
		}
		if *deadline != "" {
			body["deadline"] = *deadline
		}
		if *charID != 0 {
			body["characterId"] = *charID
		}
		var created struct {
			ID int `json:"id"`
		}
		if _, err := g.client().request(http.MethodPost, "/v2/admin/distributions", body, &created); err != nil {
			writef(stderr, "distribution add: %v\n", err)
			return 1
		}
		writef(stdout, "Distribution %d created with %d item(s).\n", created.ID, len(parsed))
		return 0
	default:
		writef(stderr, "distribution: unknown subcommand %q\n", args[0])
		return 2
	}
}

// parseItems turns "123:1,456:2" into the API's item rows.
func parseItems(raw string) ([]map[string]interface{}, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("--items is required, e.g. --items 123:1")
	}
	var out []map[string]interface{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		pair := strings.SplitN(part, ":", 2)
		itemID, err := strconv.Atoi(pair[0])
		if err != nil {
			return nil, fmt.Errorf("item %q: id is not a number", part)
		}
		qty := 1
		if len(pair) == 2 {
			if qty, err = strconv.Atoi(pair[1]); err != nil || qty <= 0 {
				return nil, fmt.Errorf("item %q: quantity must be a positive number", part)
			}
		}
		out = append(out, map[string]interface{}{"itemType": 0, "itemId": itemID, "quantity": qty})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--items listed no item")
	}
	return out, nil
}

func cmdEvent(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeln(stderr, "event: expected list, start or stop")
		return 2
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("event list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		raw, err := g.client().request(http.MethodGet, "/v2/admin/events", nil, nil)
		if err != nil {
			writef(stderr, "event list: %v\n", err)
			return 1
		}
		writeln(stdout, string(raw))
		return 0
	case "start":
		fs := flag.NewFlagSet("event start", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		startTime := fs.String("at", "", "optional RFC 3339 start time (default now)")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		kind, ok := eventType(fs, stderr, "event start")
		if !ok {
			return 2
		}
		body := map[string]interface{}{}
		if *startTime != "" {
			body["startTime"] = *startTime
		}
		if _, err := g.client().request(http.MethodPut, "/v2/admin/events/"+kind, body, nil); err != nil {
			writef(stderr, "event start: %v\n", err)
			return 1
		}
		writef(stdout, "Event %s started.\n", kind)
		return 0
	case "stop":
		fs := flag.NewFlagSet("event stop", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		kind, ok := eventType(fs, stderr, "event stop")
		if !ok {
			return 2
		}
		var resp struct {
			Removed int64 `json:"removed"`
		}
		if _, err := g.client().request(http.MethodDelete, "/v2/admin/events/"+kind, nil, &resp); err != nil {
			writef(stderr, "event stop: %v\n", err)
			return 1
		}
		writef(stdout, "Event %s stopped (%d row(s) removed).\n", kind, resp.Removed)
		return 0
	default:
		writef(stderr, "event: unknown subcommand %q\n", args[0])
		return 2
	}
}

func eventType(fs *flag.FlagSet, stderr io.Writer, cmd string) (string, bool) {
	if fs.NArg() != 1 {
		writef(stderr, "%s: expected festa|diva|vs|mezfes\n", cmd)
		return "", false
	}
	kind := fs.Arg(0)
	switch kind {
	case "festa", "diva", "vs", "mezfes":
		return kind, true
	}
	writef(stderr, "%s: %q is not an event type (festa, diva, vs, mezfes)\n", cmd, kind)
	return "", false
}

func cmdContent(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "reload" {
		writeln(stderr, "content: expected reload")
		return 2
	}
	fs := flag.NewFlagSet("content reload", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args[1:]); err != nil {
		return 2
	}
	var resp struct {
		Dir   string `json:"dir"`
		Files []struct {
			Path     string `json:"path"`
			Table    string `json:"table"`
			Inserted int64  `json:"inserted"`
			Updated  int64  `json:"updated"`
			Deleted  int64  `json:"deleted"`
		} `json:"files"`
	}
	raw, err := g.client().request(http.MethodPost, "/v2/admin/content/reload", nil, &resp)
	if err != nil {
		writef(stderr, "content reload: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	writef(stdout, "Reloaded %d file(s) from %s.\n", len(resp.Files), resp.Dir)
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	writeln(tw, "TABLE\tINSERTED\tUPDATED\tDELETED\tFILE")
	for _, f := range resp.Files {
		writef(tw, "%s\t%d\t%d\t%d\t%s\n", f.Table, f.Inserted, f.Updated, f.Deleted, f.Path)
	}
	_ = tw.Flush()
	return 0
}

func cmdAudit(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	limit := fs.Int("limit", 50, "maximum entries")
	actor := fs.Uint("actor", 0, "only entries by this operator user ID")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	path := fmt.Sprintf("/v2/admin/audit?limit=%d", *limit)
	if *actor != 0 {
		path += fmt.Sprintf("&actor=%d", *actor)
	}
	var resp struct {
		Entries []struct {
			ID        int64   `json:"id"`
			CreatedAt string  `json:"createdAt"`
			ActorID   *uint32 `json:"actorId"`
			KeyID     *int    `json:"keyId"`
			Action    string  `json:"action"`
			Target    string  `json:"target"`
			Detail    string  `json:"detail"`
			Remote    string  `json:"remote"`
		} `json:"entries"`
	}
	raw, err := g.client().request(http.MethodGet, path, nil, &resp)
	if err != nil {
		writef(stderr, "audit: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	if len(resp.Entries) == 0 {
		writeln(stdout, "No audit entries.")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	writeln(tw, "WHEN\tACTOR\tKEY\tACTION\tTARGET\tDETAIL")
	for _, e := range resp.Entries {
		actorID := "-"
		if e.ActorID != nil {
			actorID = strconv.FormatUint(uint64(*e.ActorID), 10)
		}
		key := "-"
		if e.KeyID != nil {
			key = strconv.Itoa(*e.KeyID)
		}
		writef(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			shortTime(e.CreatedAt), actorID, key, e.Action, orDash(e.Target), truncate(e.Detail, 48))
	}
	_ = tw.Flush()
	return 0
}

func cmdConfig(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "show" {
		writeln(stderr, "config: expected show")
		return 2
	}
	fs := flag.NewFlagSet("config show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args[1:]); err != nil {
		return 2
	}
	raw, err := g.client().request(http.MethodGet, "/v2/admin/config", nil, nil)
	if err != nil {
		writef(stderr, "config show: %v\n", err)
		return 1
	}
	writeln(stdout, string(raw))
	return 0
}

func cmdVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	raw, err := g.client().request(http.MethodGet, "/v2/version", nil, nil)
	if err != nil {
		writef(stderr, "version: %v\n", err)
		return 1
	}
	writeln(stdout, string(raw))
	return 0
}

// ── helpers ────────────────────────────────────────────────────────────────

// parseSubFlags parses a subcommand's arguments while tolerating flags that
// follow positional ones. GNU-style "op 4 on --server URL" is what people
// type, but Go's flag package stops at the first non-flag argument, and the
// global flags would then be silently ignored (as would a subcommand flag
// like --items after an argument). Flags are parsed first, positionals are
// collected separately, so interspersed arguments never reach flag.Parse.
//
// Unknown flags are passed through so the flag set reports them instead of
// the parser silently swallowing them.
func parseSubFlags(fs *flag.FlagSet, args []string) error {
	var flags []string
	var positional []string
	known := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) { known[f.Name] = true })
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		switch {
		case strings.ContainsRune(name, '='):
			// --key=value carries its own value.
		case !known[name]:
			// Unknown: let flag.Parse reject it with its own message.
		case !isBoolFlag(fs, name):
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	if err := fs.Parse(flags); err != nil {
		return err
	}
	if len(positional) > 0 {
		if err := fs.Parse(append(flags, positional...)); err != nil {
			return err
		}
	}
	return nil
}

func isBoolFlag(fs *flag.FlagSet, name string) bool {
	f := fs.Lookup(name)
	if f == nil {
		return false
	}
	bf, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && bf.IsBoolFlag()
}

func singleUserID(fs *flag.FlagSet, stderr io.Writer, cmd string) (int, bool) {
	if fs.NArg() != 1 {
		writef(stderr, "%s: expected exactly one user id\n", cmd)
		return 0, false
	}
	id, err := strconv.Atoi(fs.Arg(0))
	if err != nil || id <= 0 {
		writef(stderr, "%s: %q is not a user id\n", cmd, fs.Arg(0))
		return 0, false
	}
	return id, true
}

func singleID(fs *flag.FlagSet, stderr io.Writer, cmd string) (int, bool) {
	if fs.NArg() != 1 {
		writef(stderr, "%s: expected exactly one id\n", cmd)
		return 0, false
	}
	id, err := strconv.Atoi(fs.Arg(0))
	if err != nil || id <= 0 {
		writef(stderr, "%s: %q is not an id\n", cmd, fs.Arg(0))
		return 0, false
	}
	return id, true
}

// deleteByID implements the "delete <id>" shape shared by notices and
// distributions.
func deleteByID(args []string, stdout, stderr io.Writer, cmd, prefix string) int {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	id, ok := singleID(fs, stderr, cmd)
	if !ok {
		return 2
	}
	if _, err := g.client().request(http.MethodDelete, fmt.Sprintf("%s%d", prefix, id), nil, nil); err != nil {
		writef(stderr, "%s: %v\n", cmd, err)
		return 1
	}
	writef(stdout, "%s %d deleted.\n", strings.TrimSuffix(cmd, " delete"), id)
	return 0
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
