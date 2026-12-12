package i18n

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"

	"erupe-ce/common/stringsupport"
)

// Key is one language of localized database text, e.g. "jp", "fr".
type Key = string

// Codes are the languages a player can choose, and the keys a language map
// may use. "jp" is the canonical source; the rest are translations.
var Codes = []Key{"jp", "en", "fr", "es", "zh"}

// Valid reports whether code is one of Codes.
func Valid(code string) bool {
	for _, c := range Codes {
		if c == code {
			return true
		}
	}
	return false
}

// Text is a database-backed string that may hold several languages.
//
// It scans and stores exactly what channelserver.LocalizedString does — a
// language map is JSON text in the column, a plain string stays a plain
// string — so a row written by one is read by the other, and every existing
// row keeps working with no migration.
//
// It lives in its own package because both the channel server (SQL queries)
// and the HTTP API (admin).MoveItem etc.) need it, and importing the channel
// server from the API would pull the whole game server into the operator
// binary path. It is a narrower type on purpose: there is no resolution
// here, because resolution needs the encoding rules and those differ by
// surface (see channelserver.LocalizedString.Resolve and the mail note in
// channelserver/svc_mail.go).
type Text struct {
	plain  string
	values map[string]string
}

// Plain wraps a single-language value.
func Plain(s string) Text { return Text{plain: s} }

// FromMap wraps a language map.
func FromMap(values map[string]string) Text { return Text{values: values} }

// Resolve returns the value for lang, then the plain form, then the fallback
// order jp, en, any non-empty entry. It returns "" when nothing is set.
func (t Text) Resolve(lang string) string {
	if t.values == nil {
		return t.plain
	}
	if v, ok := t.values[lang]; ok && v != "" {
		return v
	}
	if t.plain != "" {
		return t.plain
	}
	for _, fb := range []string{"jp", "en"} {
		if v, ok := t.values[fb]; ok && v != "" {
			return v
		}
	}
	for _, v := range t.values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Lengths returns the wire length in bytes of the value in fallback and the
// longest form any language reaches, where the wire is CP932. Callers that
// write a length-limited string use it to refuse a value that would be cut
// instead of letting the client show a truncated one.
func (t Text) Lengths(fallback string) (fallbackLen, maxLen int) {
	fallbackLen = wireLength(t.Resolve(fallback))
	if t.values == nil {
		return fallbackLen, fallbackLen
	}
	maxLen = fallbackLen
	for lang := range t.values {
		if n := wireLength(t.Resolve(lang)); n > maxLen {
			maxLen = n
		}
	}
	return fallbackLen, maxLen
}

// wireLength is the encoded byte length of a value on the channel wire.
func wireLength(s string) int {
	return len(stringsupport.UTF8ToCP932(s))
}

// IsLocalized reports whether the value was written as a language map.
func (t Text) IsLocalized() bool { return t.values != nil }

// Map returns a copy of the language map, or nil for a plain value. Used by
// the admin API to show what a row actually holds.
func (t Text) Map() map[string]string {
	if t.values == nil {
		return nil
	}
	out := make(map[string]string, len(t.values))
	for k, v := range t.values {
		out[k] = v
	}
	return out
}

// UnmarshalJSON accepts a JSON string or a language map.
func (t *Text) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if trimmed[0] == '"' {
		return json.Unmarshal([]byte(trimmed), &t.plain)
	}
	return json.Unmarshal([]byte(trimmed), &t.values)
}

// MarshalJSON round-trips: plain strings stay plain, maps stay maps.
func (t Text) MarshalJSON() ([]byte, error) {
	if t.values != nil {
		return json.Marshal(t.values)
	}
	return json.Marshal(t.plain)
}

// Scan implements sql.Scanner. Only a valid string map is read as localized
// text; a plain string that happens to start with "{" stays itself.
func (t *Text) Scan(value any) error {
	switch v := value.(type) {
	case nil:
		t.plain, t.values = "", nil
		return nil
	case string:
		return t.scanText(v)
	case []byte:
		return t.scanText(string(v))
	default:
		return fmt.Errorf("i18n text: cannot scan %T", value)
	}
}

func (t *Text) scanText(s string) error {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") {
		var values map[string]string
		if err := json.Unmarshal([]byte(trimmed), &values); err == nil && values != nil {
			t.plain, t.values = "", values
			return nil
		}
	}
	t.plain, t.values = s, nil
	return nil
}

// Value implements driver.Valuer: a map is stored as JSON, a plain string
// as-is.
func (t Text) Value() (driver.Value, error) {
	if t.values != nil {
		b, err := json.Marshal(t.values)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	return t.plain, nil
}
