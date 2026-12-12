package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"text/tabwriter"
)

// cmdKey manages the operator's own API keys. This is the one place that
// writes a secret to stdout: the plaintext token is shown once, at creation,
// and never again, so it must not go into the JSON log of a script by
// accident. --json prints it under "token".

func cmdKey(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeln(stderr, "key: expected list, create or revoke")
		return 2
	}
	switch args[0] {
	case "list":
		return cmdKeyList(args[1:], stdout, stderr)
	case "create":
		return cmdKeyCreate(args[1:], stdout, stderr)
	case "revoke":
		return cmdKeyRevoke(args[1:], stdout, stderr)
	default:
		writef(stderr, "key: unknown subcommand %q\n", args[0])
		return 2
	}
}

type apiKeyRow struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	Prefix    string `json:"prefix"`
	Scopes    string `json:"scopes"`
	CreatedAt string `json:"createdAt"`
	LastUsed  string `json:"lastUsedAt"`
	Expires   string `json:"expiresAt"`
}

func cmdKeyList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("key list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	client := g.client()
	var resp struct {
		APIKeys []apiKeyRow `json:"apiKeys"`
	}
	raw, err := client.request(http.MethodGet, "/v2/admin/api-keys", nil, &resp)
	if err != nil {
		writef(stderr, "key list: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	if len(resp.APIKeys) == 0 {
		writeln(stdout, "No API keys. Create one with: erupe-cli key create --name NAME --scope SCOPE ...")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	writeln(tw, "ID\tNAME\tPREFIX\tSCOPES\tLAST USED\tEXPIRES")
	for _, k := range resp.APIKeys {
		writef(tw, "%d\t%s\t%s\t%s\t%s\t%s\n",
			k.ID, k.Name, k.Prefix, orDash(k.Scopes), orDash(shortTime(k.LastUsed)), orDash(shortTime(k.Expires)))
	}
	_ = tw.Flush()
	return 0
}

func cmdKeyCreate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("key create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	name := fs.String("name", "", "a label for the key, e.g. 'monitoring' or 'ci'")
	expires := fs.String("expires", "", "optional RFC 3339 expiry, e.g. 2027-01-01T00:00:00Z")
	var scopes stringList
	fs.Var(&scopes, "scope", "repeatable: admin:users, admin:events, admin:raviente, admin:content, read:players")
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	if *name == "" || len(scopes) == 0 {
		writeln(stderr, "key create: --name and at least one --scope are required")
		return 2
	}
	body := map[string]interface{}{"name": *name, "scopes": []string(scopes)}
	if *expires != "" {
		body["expiresAt"] = *expires
	}
	client := g.client()
	var resp struct {
		apiKeyRow
		Token string `json:"token"`
	}
	raw, err := client.request(http.MethodPost, "/v2/admin/api-keys", body, &resp)
	if err != nil {
		writef(stderr, "key create: %v\n", err)
		return 1
	}
	if g.json {
		writeln(stdout, string(raw))
		return 0
	}
	writef(stdout, "Created key %d (%s) with scopes %s.\n", resp.ID, resp.Name, orDash(resp.Scopes))
	writeln(stdout, "Token (shown once, store it now):")
	writeln(stdout, "  "+resp.Token)
	writeln(stdout, "Use it with: export ERUPE_API_TOKEN=<token>")
	return 0
}

func cmdKeyRevoke(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("key revoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	g := addGlobalFlags(fs)
	if err := parseSubFlags(fs, args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		writeln(stderr, "key revoke: expected exactly one key id")
		return 2
	}
	id, err := strconv.Atoi(fs.Arg(0))
	if err != nil || id <= 0 {
		writef(stderr, "key revoke: %q is not a key id\n", fs.Arg(0))
		return 2
	}
	client := g.client()
	if _, err := client.request(http.MethodDelete, "/v2/admin/api-keys/"+strconv.Itoa(id), nil, nil); err != nil {
		writef(stderr, "key revoke: %v\n", err)
		return 1
	}
	writef(stdout, "Key %d revoked. Requests using it now fail with 401.\n", id)
	return 0
}

// stringList is a repeatable string flag.
type stringList []string

func (s *stringList) String() string { return fmt.Sprint([]string(*s)) }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// shortTime trims an RFC 3339 timestamp to its date for table output.
func shortTime(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}
