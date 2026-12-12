package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// erupe-cli shop and eventquest: the operator tasks that used to need psql
// (#16). Both are thin clients of /v2/admin; the flags mirror the API fields
// so a `--json` reply and a rendered table carry the same information.

// shopTab parses "<type>/<id>" or "<type> <id>".
func shopTab(fs *flag.FlagSet, stderr io.Writer, cmd string) (uint8, uint32, bool) {
	var raw []string
	if fs.NArg() == 1 && strings.Contains(fs.Arg(0), "/") {
		raw = strings.SplitN(fs.Arg(0), "/", 2)
	} else {
		raw = fs.Args()
	}
	if len(raw) != 2 {
		writef(stderr, "%s: expected a shop tab as <type>/<id>\n", cmd)
		return 0, 0, false
	}
	shopType, errT := strconv.ParseUint(raw[0], 10, 8)
	shopID, errID := strconv.ParseUint(raw[1], 10, 32)
	if errT != nil || errID != nil {
		writef(stderr, "%s: %q is not a shop tab (type 0-255, id a number)\n", cmd, strings.Join(raw, "/"))
		return 0, 0, false
	}
	return uint8(shopType), uint32(shopID), true
}

func shopPath(shopType uint8, shopID uint32) string {
	return fmt.Sprintf("/v2/admin/shops/%d/%d", shopType, shopID)
}

type shopItemJSON struct {
	ID          uint32  `json:"id"`
	ItemID      uint32  `json:"itemId"`
	Cost        uint32  `json:"cost"`
	Quantity    uint16  `json:"quantity"`
	MinHR       *uint16 `json:"minHr"`
	MinSR       *uint16 `json:"minSr"`
	MinGR       *uint16 `json:"minGr"`
	StoreLevel  *uint16 `json:"storeLevel"`
	MaxQuantity *uint16 `json:"maxQuantity"`
	RoadFloors  *uint16 `json:"roadFloors"`
	RoadFatalis *uint16 `json:"roadFatalis"`
}

// shopBody turns the flags that were actually set into a request body, so a
// PATCH only sends what the operator chose to change.
func shopBody(fs *flag.FlagSet, id, itemID, cost, quantity, storeLevel *int) map[string]interface{} {
	body := map[string]interface{}{}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["id"] && id != nil {
		body["id"] = *id
	}
	if set["item"] {
		body["itemId"] = *itemID
	}
	if set["cost"] {
		body["cost"] = *cost
	}
	if set["quantity"] {
		body["quantity"] = *quantity
	}
	if set["level"] {
		body["storeLevel"] = *storeLevel
	}
	return body
}

func cmdShop(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeln(stderr, "shop: expected list, add, set or delete")
		return 2
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("shop list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		shopType, shopID, ok := shopTab(fs, stderr, "shop list")
		if !ok {
			return 2
		}
		var resp struct {
			Items       []shopItemJSON `json:"items"`
			MaxItemRows int            `json:"maxItemRows"`
			Truncated   bool           `json:"truncated"`
		}
		raw, err := g.client().request(http.MethodGet, shopPath(shopType, shopID), nil, &resp)
		if err != nil {
			writef(stderr, "shop list: %v\n", err)
			return 1
		}
		if g.json {
			writeln(stdout, string(raw))
			return 0
		}
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		writeln(tw, "ID\tITEM\tCOST\tQTY\tMIN HR\tSTORE LVL")
		for _, it := range resp.Items {
			writeln(tw, fmt.Sprintf("%d\t%d\t%d\t%d\t%d\t%d",
				it.ID, it.ItemID, it.Cost, it.Quantity, derefU16(it.MinHR), derefU16(it.StoreLevel)))
		}
		_ = tw.Flush()
		writef(stdout, "\n%d row(s) in shop %d/%d.\n", len(resp.Items), shopType, shopID)
		if resp.Truncated {
			// Worth saying out loud: the client keeps the first N rows in this
			// order and drops the rest, whatever they cost.
			writef(stderr, "warning: over %d rows; players only see the first %d (cheapest first)\n",
				resp.MaxItemRows, resp.MaxItemRows)
		}
		return 0
	case "add", "set":
		fs := flag.NewFlagSet("shop "+args[0], flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		id := fs.Int("id", 0, "row id (the item hash the client knows)")
		itemID := fs.Int("item", 0, "item id")
		cost := fs.Int("cost", 0, "price")
		quantity := fs.Int("quantity", 1, "quantity given per purchase")
		storeLevel := fs.Int("level", 0, "store level required (0-255)")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		shopType, shopID, ok := shopTab(fs, stderr, "shop "+args[0])
		if !ok {
			return 2
		}
		body := shopBody(fs, id, itemID, cost, quantity, storeLevel)
		if args[0] == "set" {
			if *id == 0 {
				writeln(stderr, "shop set: --id is required")
				return 2
			}
			path := fmt.Sprintf("%s/%d", shopPath(shopType, shopID), *id)
			if _, err := g.client().request(http.MethodPatch, path, body, nil); err != nil {
				writef(stderr, "shop set: %v\n", err)
				return 1
			}
			writef(stdout, "Shop row %d updated.\n", *id)
			return 0
		}
		if *id == 0 || *itemID == 0 {
			writeln(stderr, "shop add: --id and --item are required")
			return 2
		}
		if _, err := g.client().request(http.MethodPost, shopPath(shopType, shopID), body, nil); err != nil {
			writef(stderr, "shop add: %v\n", err)
			return 1
		}
		writef(stdout, "Shop row %d added to %d/%d.\n", *id, shopType, shopID)
		return 0
	case "delete":
		fs := flag.NewFlagSet("shop delete", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		rowID := fs.Int("id", 0, "row id")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		shopType, shopID, ok := shopTab(fs, stderr, "shop delete")
		if !ok {
			return 2
		}
		if *rowID == 0 {
			writeln(stderr, "shop delete: --id is required")
			return 2
		}
		path := fmt.Sprintf("%s/%d", shopPath(shopType, shopID), *rowID)
		if _, err := g.client().request(http.MethodDelete, path, nil, nil); err != nil {
			writef(stderr, "shop delete: %v\n", err)
			return 1
		}
		writef(stdout, "Shop row %d deleted.\n", *rowID)
		return 0
	default:
		writef(stderr, "shop: unknown subcommand %q\n", args[0])
		return 2
	}
}

func cmdEventQuest(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeln(stderr, "eventquest: expected list, set or reset")
		return 2
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("eventquest list", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		var rows []struct {
			ID           uint32     `json:"id"`
			QuestType    *uint8     `json:"questType"`
			QuestID      *int       `json:"questId"`
			StartTime    *time.Time `json:"startTime"`
			ActiveDays   *int       `json:"activeDays"`
			InactiveDays *int       `json:"inactiveDays"`
		}
		raw, err := g.client().request(http.MethodGet, "/v2/admin/event-quests", nil, &rows)
		if err != nil {
			writef(stderr, "eventquest list: %v\n", err)
			return 1
		}
		if g.json {
			writeln(stdout, string(raw))
			return 0
		}
		tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		writeln(tw, "ID\tTYPE\tQUEST\tSTART\tACTIVE\tINACTIVE")
		for _, r := range rows {
			writeln(tw, fmt.Sprintf("%d\t%d\t%d\t%s\t%d\t%d",
				r.ID, derefU8(r.QuestType), derefInt(r.QuestID), formatTime(r.StartTime),
				derefInt(r.ActiveDays), derefInt(r.InactiveDays)))
		}
		_ = tw.Flush()
		writef(stdout, "\n%d event quest row(s).\n", len(rows))
		return 0
	case "set":
		fs := flag.NewFlagSet("eventquest set", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		id := fs.Int("id", 0, "row id")
		startTime := fs.String("at", "", "new start time (RFC 3339)")
		active := fs.Int("active", -1, "active days")
		inactive := fs.Int("inactive", -1, "inactive days")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		if *id == 0 {
			writeln(stderr, "eventquest set: --id is required")
			return 2
		}
		body := map[string]interface{}{}
		if *startTime != "" {
			body["startTime"] = *startTime
		}
		if *active >= 0 {
			body["activeDays"] = *active
		}
		if *inactive >= 0 {
			body["inactiveDays"] = *inactive
		}
		if len(body) == 0 {
			writeln(stderr, "eventquest set: nothing to change (use --at, --active or --inactive)")
			return 2
		}
		path := fmt.Sprintf("/v2/admin/event-quests/%d", *id)
		if _, err := g.client().request(http.MethodPatch, path, body, nil); err != nil {
			writef(stderr, "eventquest set: %v\n", err)
			return 1
		}
		writef(stdout, "Event quest %d updated.\n", *id)
		return 0
	case "reset":
		fs := flag.NewFlagSet("eventquest reset", flag.ContinueOnError)
		fs.SetOutput(stderr)
		g := addGlobalFlags(fs)
		startTime := fs.String("at", "", "start time for every row (RFC 3339; default now)")
		if err := parseSubFlags(fs, args[1:]); err != nil {
			return 2
		}
		body := map[string]interface{}{}
		if *startTime != "" {
			body["startTime"] = *startTime
		}
		var resp struct {
			StartTime time.Time `json:"startTime"`
			Rows      int       `json:"rows"`
		}
		raw, err := g.client().request(http.MethodPost, "/v2/admin/event-quests/reset", body, &resp)
		if err != nil {
			writef(stderr, "eventquest reset: %v\n", err)
			return 1
		}
		if g.json {
			writeln(stdout, string(raw))
			return 0
		}
		writef(stdout, "Rotation restarted from %s on %d row(s).\n",
			resp.StartTime.Format(time.RFC3339), resp.Rows)
		return 0
	default:
		writef(stderr, "eventquest: unknown subcommand %q\n", args[0])
		return 2
	}
}

func derefU16(p *uint16) uint16 {
	if p == nil {
		return 0
	}
	return *p
}

func derefU8(p *uint8) uint8 {
	if p == nil {
		return 0
	}
	return *p
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func formatTime(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return t.Format(time.RFC3339)
}
