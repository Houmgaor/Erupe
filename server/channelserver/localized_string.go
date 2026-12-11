package channelserver

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"

	"erupe-ce/common/stringsupport"
)

// LocalizedString is a JSON field that unmarshals from either a plain string
// (backwards-compatible single-language behaviour — the value is returned for
// every language) or a map keyed by language code, e.g.
//
//	"title": "リオレウス"
//	"title": { "jp": "リオレウス", "en": "Rathalos", "fr": "Rathalos" }
//
// It is the core primitive used by phase B of #188 to localize server-sent
// content (quest text, scenario strings, mail templates, ...) per session
// without breaking any existing single-language JSON file.
//
// Encoding note: strings that end up on the wire as Shift-JIS (quest text,
// scenario strings) are encoded through stringsupport.UTF8ToSJIS, which
// transliterates Latin-extended characters commonly used in European languages
// (é→e, ñ→n, ß→ss, œ→oe, ...) to ASCII. Characters with neither a Shift-JIS nor
// an ASCII equivalent are dropped. Authors can therefore write French/Spanish/
// German text naturally, but accents will not be visible in-game because the
// Frontier client font has no accented Latin glyphs.
type LocalizedString struct {
	// plain is set when the source was a bare JSON string. Treated as the
	// fallback for every language so legacy single-language files keep
	// working with no schema change.
	plain string
	// values is set when the source was a JSON object. Keys are language
	// codes (lowercase, e.g. "jp", "en", "fr", "es").
	values map[string]string
}

// NewLocalizedPlain wraps a single-language string — used internally by the
// binary-to-JSON reverse path (ParseQuestBinary etc.) where only one language
// is available from the source file.
func NewLocalizedPlain(s string) LocalizedString {
	return LocalizedString{plain: s}
}

// NewLocalizedMap wraps a language map (same shape as the JSON object form).
// Used by tests and by callers building values in memory.
func NewLocalizedMap(values map[string]string) LocalizedString {
	return LocalizedString{values: values}
}

// Lengths returns the wire length in bytes of the given fallback language and
// the longest form of the value (a short code such as "jp"; see Resolve).
// Callers that write a length-prefixed string use it to reject a value that
// does not fit the prefix, instead of letting it overflow into the next field.
func (l LocalizedString) Lengths(fallback string) (fallbackLen, maxLen int) {
	fallbackLen = wireLength(l.Resolve(fallback))
	if l.values == nil {
		return fallbackLen, fallbackLen
	}
	maxLen = fallbackLen
	for lang := range l.values {
		if n := wireLength(l.Resolve(lang)); n > maxLen {
			maxLen = n
		}
	}
	return fallbackLen, maxLen
}

// wireLength is the encoded byte length of a value on the channel wire, where
// strings are Shift-JIS.
func wireLength(s string) int {
	return len(stringsupport.UTF8ToSJIS(s))
}

// UnmarshalJSON accepts either a JSON string or a JSON object.
func (l *LocalizedString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '"' {
		return json.Unmarshal(trimmed, &l.plain)
	}
	return json.Unmarshal(trimmed, &l.values)
}

// MarshalJSON round-trips: plain strings stay plain; maps stay maps. This
// matters for the reverse ParseQuestBinary → JSON path, which should produce
// a plain string (backwards compatible), and for hypothetical editor tooling
// that reads a localized JSON, mutates it, and writes it back unchanged.
func (l LocalizedString) MarshalJSON() ([]byte, error) {
	if l.values != nil {
		return json.Marshal(l.values)
	}
	return json.Marshal(l.plain)
}

// Resolve returns the best available string for the requested language code.
// Fallback order when the requested language is missing:
//  1. The plain-string form (single-language source)
//  2. jp (the canonical source language for MH Frontier)
//  3. en (the common secondary)
//  4. Any non-empty value in the map
//
// Returns "" only when nothing is set — callers that need a non-empty value
// for binary serialization should treat that as an empty quest string, which
// the existing toShiftJIS encoder already accepts.
func (l LocalizedString) Resolve(lang string) string {
	if l.values == nil {
		return l.plain
	}
	if v, ok := l.values[lang]; ok && v != "" {
		return v
	}
	if l.plain != "" {
		return l.plain
	}
	for _, fb := range []string{"jp", "en"} {
		if v, ok := l.values[fb]; ok && v != "" {
			return v
		}
	}
	for _, v := range l.values {
		if v != "" {
			return v
		}
	}
	return ""
}

// IsLocalized reports whether the value was written as a language map (rather
// than a plain string). Mostly useful for tests and tooling.
func (l LocalizedString) IsLocalized() bool {
	return l.values != nil
}

// Scan implements sql.Scanner for database text columns. A value that looks
// like a JSON object is read as a language map (that is how content files
// store localized text); anything else is a plain single-language string, so
// existing rows keep working unchanged.
func (l *LocalizedString) Scan(value any) error {
	switch v := value.(type) {
	case nil:
		l.plain, l.values = "", nil
		return nil
	case string:
		return l.scanText(v)
	case []byte:
		return l.scanText(string(v))
	default:
		return fmt.Errorf("localized string: cannot scan %T", value)
	}
}

func (l *LocalizedString) scanText(s string) error {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") {
		var values map[string]string
		// Only a valid string map is treated as localized text. A plain
		// string that happens to start with "{" falls back to itself.
		if err := json.Unmarshal([]byte(trimmed), &values); err == nil && values != nil {
			l.plain, l.values = "", values
			return nil
		}
	}
	l.plain, l.values = s, nil
	return nil
}

// Value implements driver.Valuer: a language map is written back as JSON text,
// a plain string as-is. This lets repository code store and read the same
// column without knowing which form it holds.
func (l LocalizedString) Value() (driver.Value, error) {
	if l.values != nil {
		b, err := json.Marshal(l.values)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	return l.plain, nil
}
