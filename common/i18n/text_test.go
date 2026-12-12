package i18n

import (
	"encoding/json"
	"testing"
)

func TestTextUnmarshalAcceptsStringAndMap(t *testing.T) {
	var plain Text
	if err := json.Unmarshal([]byte(`"Rathalos"`), &plain); err != nil {
		t.Fatal(err)
	}
	if plain.IsLocalized() || plain.Resolve("fr") != "Rathalos" {
		t.Fatalf("plain: %+v", plain)
	}

	var mapped Text
	if err := json.Unmarshal([]byte(`{"jp":"リオレウス","fr":"Rathalos"}`), &mapped); err != nil {
		t.Fatal(err)
	}
	if !mapped.IsLocalized() || mapped.Resolve("fr") != "Rathalos" || mapped.Resolve("jp") != "リオレウス" {
		t.Fatalf("mapped: %+v", mapped)
	}
}

func TestTextResolveFallbackOrder(t *testing.T) {
	// requested → jp → en → any
	m := FromMap(map[string]string{"jp": "JP", "en": "EN"})
	if got := m.Resolve("fr"); got != "JP" {
		t.Errorf("missing language should fall back to jp, got %q", got)
	}
	if got := m.Resolve("en"); got != "EN" {
		t.Errorf("requested language ignored: %q", got)
	}
	// An empty entry counts as missing.
	m2 := FromMap(map[string]string{"jp": "", "es": "ES"})
	if got := m2.Resolve("jp"); got != "ES" {
		t.Errorf("empty jp should fall through, got %q", got)
	}
	if got := (Text{}).Resolve("fr"); got != "" {
		t.Errorf("empty text resolved to %q", got)
	}
}

func TestTextRoundTripsThroughJSON(t *testing.T) {
	// A plain string must stay a plain string: that is what keeps every
	// existing single-language file and row working unchanged.
	var plain Text
	if err := json.Unmarshal([]byte(`"plain"`), &plain); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(plain)
	if err != nil || string(out) != `"plain"` {
		t.Fatalf("plain round trip: %s %v", out, err)
	}

	// A map stays a map. Key order is not preserved (Go sorts map keys on
	// marshal), so compare the decoded values.
	var mapped Text
	if err := json.Unmarshal([]byte(`{"jp":"あ","fr":"a"}`), &mapped); err != nil {
		t.Fatal(err)
	}
	out, err = json.Marshal(mapped)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]string
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatalf("re-read %s: %v", out, err)
	}
	if back["jp"] != "あ" || back["fr"] != "a" || len(back) != 2 {
		t.Errorf("map round trip lost data: %s", out)
	}
}

func TestTextScansColumns(t *testing.T) {
	var v Text
	// A JSON object is a language map.
	if err := v.Scan(`{"jp":"あ"}`); err != nil || !v.IsLocalized() {
		t.Fatalf("object not read as map: %v", err)
	}
	// A plain string, even one starting with a brace, stays plain.
	if err := v.Scan(`{not json`); err != nil || v.IsLocalized() || v.Resolve("x") != "{not json" {
		t.Fatalf("bad object should stay plain: %+v %v", v, err)
	}
	if err := v.Scan(nil); err != nil || v.Resolve("x") != "" {
		t.Fatalf("nil: %+v %v", v, err)
	}
	if err := v.Scan([]byte("bytes")); err != nil || v.Resolve("x") != "bytes" {
		t.Fatalf("bytes: %+v %v", v, err)
	}
	if err := v.Scan(42); err == nil {
		t.Fatal("a non-text column value should be refused")
	}
}

func TestTextValueWritesMapAsJSON(t *testing.T) {
	v, err := FromMap(map[string]string{"jp": "あ"}).Value()
	if err != nil {
		t.Fatal(err)
	}
	if v != `{"jp":"あ"}` {
		t.Errorf("map stored as %v", v)
	}
	p, err := Plain("x").Value()
	if err != nil || p != "x" {
		t.Errorf("plain stored as %v %v", p, err)
	}
}

func TestTextMapIsACopy(t *testing.T) {
	m := FromMap(map[string]string{"jp": "a"})
	got := m.Map()
	got["jp"] = "mutated"
	if m.Resolve("jp") != "a" {
		t.Error("Map() exposed the internal map")
	}
	if Plain("x").Map() != nil {
		t.Error("a plain value has no map")
	}
}

func TestValidCodes(t *testing.T) {
	for _, c := range Codes {
		if !Valid(c) {
			t.Errorf("%s not valid", c)
		}
	}
	if Valid("de") {
		t.Error("de accepted")
	}
}
