package main

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// erupe-cli mail and lang: the two language-aware operator tasks. `mail`
// sends a system message that each recipient reads in their own language;
// `lang` sets or clears a player's preference, which is also what `!lang`
// does from inside the game.

func cmdMail(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mail", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	to := fs.String("to", "", "recipient character ids, comma-separated")
	user := fs.Int("user", 0, "every character of this account id")
	all := fs.Bool("all", false, "every character on the server")
	subject := fs.String("subject", "", "subject, one string or a JSON language map")
	body := fs.String("body", "", "body, one string or a JSON language map")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	if *subject == "" {
		writeln(stderr, "mail: --subject is required")
		return 2
	}
	payload := map[string]interface{}{}
	switch {
	case *all:
		payload["all"] = true
	case *user != 0:
		payload["userId"] = *user
	case *to != "":
		ids, ok := parseCharIDs(*to)
		if !ok {
			writef(stderr, "mail: --to %q is not a list of character ids\n", *to)
			return 2
		}
		payload["recipients"] = ids
	default:
		writeln(stderr, "mail: name --to, --user or --all")
		return 2
	}
	// The client shows 15 CP932 bytes of subject; refusing here saves a round
	// trip and explains what is wrong.
	if text, ok := parseTextField(*subject); ok {
		payload["subject"] = text
	} else {
		writef(stderr, "mail: --subject is neither a string nor a JSON language map\n")
		return 2
	}
	if *body != "" {
		if text, ok := parseTextField(*body); ok {
			payload["body"] = text
		} else {
			writef(stderr, "mail: --body is neither a string nor a JSON language map\n")
			return 2
		}
	}

	var resp struct {
		Sent      int            `json:"sent"`
		Languages map[string]int `json:"languages"`
	}
	raw, err := g.client().request(http.MethodPost, "/v2/admin/mail", payload, &resp)
	if err != nil {
		writef(stderr, "mail: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	parts := make([]string, 0, len(resp.Languages))
	for lang, n := range resp.Languages {
		if lang == "" {
			lang = "(server default)"
		}
		parts = append(parts, lang+"="+strconv.Itoa(n))
	}
	sort.Strings(parts)
	writef(stdout, "Sent to %d character(s): %s\n", resp.Sent, strings.Join(parts, ", "))
	return 0
}

// parseTextField takes a plain string or a JSON object of language → text.
func parseTextField(s string) (interface{}, bool) {
	if strings.HasPrefix(strings.TrimSpace(s), "{") {
		var m map[string]string
		if err := json.Unmarshal([]byte(s), &m); err == nil && len(m) > 0 {
			return m, true
		}
		return nil, false
	}
	return s, true
}

func parseCharIDs(s string) ([]uint32, bool) {
	var out []uint32
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || n == 0 {
			return nil, false
		}
		out = append(out, uint32(n))
	}
	return out, len(out) > 0
}

func cmdLang(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("lang", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	clear := fs.Bool("clear", false, "remove the preference, back to the server default")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	// Two shapes: `lang <id> <code>` and `lang <id> --clear`.
	if fs.NArg() < 1 {
		writeln(stderr, "lang: expected <userID> <en|jp|fr|es|zh>, or <userID> --clear")
		return 2
	}
	id, err := strconv.Atoi(fs.Arg(0))
	if err != nil || id <= 0 {
		writef(stderr, "lang: %q is not a user id\n", fs.Arg(0))
		return 2
	}
	body := map[string]interface{}{"language": ""}
	if !*clear {
		if fs.NArg() != 2 {
			writeln(stderr, "lang: expected <userID> <en|jp|fr|es|zh>, or <userID> --clear")
			return 2
		}
		body["language"] = fs.Arg(1)
	}
	var resp struct {
		Language *string `json:"language"`
	}
	if _, err := g.client().request(http.MethodPatch, "/v2/admin/users/"+strconv.Itoa(id), body, &resp); err != nil {
		writef(stderr, "lang: %v\n", err)
		return 1
	}
	if resp.Language != nil && *resp.Language != "" {
		writef(stdout, "User %d reads in %s.\n", id, *resp.Language)
	} else {
		writef(stdout, "User %d has no language preference (server default).\n", id)
	}
	return 0
}
