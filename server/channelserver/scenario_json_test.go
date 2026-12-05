package channelserver

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"testing"
)

// ── test helpers ─────────────────────────────────────────────────────────────

// buildTestSubheaderChunk constructs a minimal sub-header format chunk.
// metadata is zero-filled to metaSize bytes.
func buildTestSubheaderChunk(t *testing.T, strings []string, metaSize int) []byte {
	t.Helper()
	var strBuf bytes.Buffer
	for _, s := range strings {
		sjis, err := scenarioEncodeShiftJIS(s)
		if err != nil {
			t.Fatalf("encode %q: %v", s, err)
		}
		strBuf.Write(sjis)
	}
	strBuf.WriteByte(0xFF) // end sentinel

	totalSize := 8 + metaSize + strBuf.Len()
	meta := make([]byte, metaSize) // zero metadata

	var buf bytes.Buffer
	buf.WriteByte(0x01)                 // type
	buf.WriteByte(0x00)                 // pad
	buf.WriteByte(byte(totalSize))      // size lo
	buf.WriteByte(byte(totalSize >> 8)) // size hi
	buf.WriteByte(byte(len(strings)))   // entry count
	buf.WriteByte(0x00)                 // unknown1
	buf.WriteByte(byte(metaSize))       // metadata total
	buf.WriteByte(0x00)                 // unknown2
	buf.Write(meta)
	buf.Write(strBuf.Bytes())
	return buf.Bytes()
}

// buildTestInlineChunk constructs an inline-format chunk0.
func buildTestInlineChunk(t *testing.T, strings []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	for i, s := range strings {
		buf.WriteByte(byte(i + 1)) // 1-based index
		sjis, err := scenarioEncodeShiftJIS(s)
		if err != nil {
			t.Fatalf("encode %q: %v", s, err)
		}
		buf.Write(sjis)
	}
	return buf.Bytes()
}

// buildTestScenarioBinary assembles a complete scenario container for testing.
func buildTestScenarioBinary(t *testing.T, c0, c1 []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.BigEndian, uint32(len(c0))); err != nil {
		t.Fatal(err)
	}
	if err := binary.Write(&buf, binary.BigEndian, uint32(len(c1))); err != nil {
		t.Fatal(err)
	}
	buf.Write(c0)
	buf.Write(c1)
	// c2 size = 0
	if err := binary.Write(&buf, binary.BigEndian, uint32(0)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// extractStringsFromScenario parses a binary and returns all strings it contains.
func extractStringsFromScenario(t *testing.T, data []byte) []string {
	t.Helper()
	s, err := ParseScenarioBinary(data)
	if err != nil {
		t.Fatalf("ParseScenarioBinary: %v", err)
	}
	var result []string
	if s.Chunk0 != nil {
		if s.Chunk0.Subheader != nil {
			for _, ls := range s.Chunk0.Subheader.Strings {
				result = append(result, ls.Resolve(""))
			}
		}
		for _, e := range s.Chunk0.Inline {
			result = append(result, e.Text.Resolve(""))
		}
	}
	if s.Chunk1 != nil && s.Chunk1.Subheader != nil {
		for _, ls := range s.Chunk1.Subheader.Strings {
			result = append(result, ls.Resolve(""))
		}
	}
	return result
}

// ── parse tests ──────────────────────────────────────────────────────────────

func TestParseScenarioBinary_TooShort(t *testing.T) {
	_, err := ParseScenarioBinary([]byte{0x00, 0x01})
	if err == nil {
		t.Error("expected error for short input")
	}
}

func TestParseScenarioBinary_EmptyChunks(t *testing.T) {
	data := buildTestScenarioBinary(t, nil, nil)
	s, err := ParseScenarioBinary(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s.Chunk0 != nil || s.Chunk1 != nil {
		t.Error("expected chunk0 and chunk1 to be nil for an empty scenario")
	}
	// buildTestScenarioBinary writes a zero chunk2 size field; it is preserved
	// as an empty chunk2 so the container round-trips exactly.
	if s.Chunk2 != nil && s.Chunk2.Data != "" {
		t.Errorf("chunk2 data = %q, want empty", s.Chunk2.Data)
	}
	jsonData, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	compiled, err := CompileScenarioJSON(jsonData, "")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if !bytes.Equal(data, compiled) {
		t.Errorf("empty scenario did not round-trip:\n  original: % x\n  compiled: % x", data, compiled)
	}
}

func TestParseScenarioBinary_SubheaderChunk0(t *testing.T) {
	c0 := buildTestSubheaderChunk(t, []string{"Quest A", "Quest B"}, 4)
	data := buildTestScenarioBinary(t, c0, nil)

	s, err := ParseScenarioBinary(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s.Chunk0 == nil || s.Chunk0.Subheader == nil {
		t.Fatal("expected chunk0 subheader")
	}
	got := s.Chunk0.Subheader.Strings
	want := []string{"Quest A", "Quest B"}
	if len(got) != len(want) {
		t.Fatalf("string count: got %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Resolve("") != want[i] {
			t.Errorf("[%d]: got %q, want %q", i, got[i].Resolve(""), want[i])
		}
	}
}

func TestParseScenarioBinary_InlineChunk0(t *testing.T) {
	c0 := buildTestInlineChunk(t, []string{"Item1", "Item2"})
	data := buildTestScenarioBinary(t, c0, nil)

	s, err := ParseScenarioBinary(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s.Chunk0 == nil || len(s.Chunk0.Inline) == 0 {
		t.Fatal("expected chunk0 inline entries")
	}
	want := []string{"Item1", "Item2"}
	for i, e := range s.Chunk0.Inline {
		if got := e.Text.Resolve(""); got != want[i] {
			t.Errorf("[%d]: got %q, want %q", i, got, want[i])
		}
	}
}

func TestParseScenarioBinary_BothChunks(t *testing.T) {
	c0 := buildTestSubheaderChunk(t, []string{"Quest"}, 4)
	c1 := buildTestSubheaderChunk(t, []string{"NPC1", "NPC2"}, 8)
	data := buildTestScenarioBinary(t, c0, c1)

	strings := extractStringsFromScenario(t, data)
	want := []string{"Quest", "NPC1", "NPC2"}
	if len(strings) != len(want) {
		t.Fatalf("string count: got %d, want %d", len(strings), len(want))
	}
	for i := range want {
		if strings[i] != want[i] {
			t.Errorf("[%d]: got %q, want %q", i, strings[i], want[i])
		}
	}
}

func TestParseScenarioBinary_Japanese(t *testing.T) {
	c0 := buildTestSubheaderChunk(t, []string{"テスト", "日本語"}, 4)
	data := buildTestScenarioBinary(t, c0, nil)

	s, err := ParseScenarioBinary(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"テスト", "日本語"}
	got := s.Chunk0.Subheader.Strings
	for i := range want {
		if got[i].Resolve("") != want[i] {
			t.Errorf("[%d]: got %q, want %q", i, got[i].Resolve(""), want[i])
		}
	}
}

// ── compile tests ─────────────────────────────────────────────────────────────

func TestCompileScenarioJSON_Subheader(t *testing.T) {
	input := &ScenarioJSON{
		Chunk0: &ScenarioChunk0JSON{
			Subheader: &ScenarioSubheaderJSON{
				Type:     0x01,
				Unknown1: 0x00,
				Unknown2: 0x00,
				Metadata: "AAAABBBB", // base64 of 6 zero bytes
				Strings:  []LocalizedString{NewLocalizedPlain("Hello"), NewLocalizedPlain("World")},
			},
		},
	}

	jsonData, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	compiled, err := CompileScenarioJSON(jsonData, "")
	if err != nil {
		t.Fatalf("CompileScenarioJSON: %v", err)
	}

	// Parse the compiled output and verify strings survive
	result, err := ParseScenarioBinary(compiled)
	if err != nil {
		t.Fatalf("ParseScenarioBinary on compiled output: %v", err)
	}
	if result.Chunk0 == nil || result.Chunk0.Subheader == nil {
		t.Fatal("expected chunk0 subheader in compiled output")
	}
	want := []string{"Hello", "World"}
	got := result.Chunk0.Subheader.Strings
	for i := range want {
		if i >= len(got) || got[i].Resolve("") != want[i] {
			t.Errorf("[%d]: got %q, want %q", i, got[i].Resolve(""), want[i])
		}
	}
}

func TestCompileScenarioJSON_Inline(t *testing.T) {
	input := &ScenarioJSON{
		Chunk0: &ScenarioChunk0JSON{
			Inline: []ScenarioInlineEntry{
				{Index: 1, Text: NewLocalizedPlain("Sword")},
				{Index: 2, Text: NewLocalizedPlain("Shield")},
			},
		},
	}
	jsonData, _ := json.Marshal(input)
	compiled, err := CompileScenarioJSON(jsonData, "")
	if err != nil {
		t.Fatalf("CompileScenarioJSON: %v", err)
	}

	result, err := ParseScenarioBinary(compiled)
	if err != nil {
		t.Fatalf("ParseScenarioBinary: %v", err)
	}
	if result.Chunk0 == nil || len(result.Chunk0.Inline) != 2 {
		t.Fatal("expected 2 inline entries")
	}
	if got := result.Chunk0.Inline[0].Text.Resolve(""); got != "Sword" {
		t.Errorf("got %q, want Sword", got)
	}
	if got := result.Chunk0.Inline[1].Text.Resolve(""); got != "Shield" {
		t.Errorf("got %q, want Shield", got)
	}
}

// ── round-trip tests ─────────────────────────────────────────────────────────

func TestScenarioRoundTrip_Subheader(t *testing.T) {
	original := buildTestScenarioBinary(t,
		buildTestSubheaderChunk(t, []string{"QuestName", "Description"}, 0x14),
		buildTestSubheaderChunk(t, []string{"Dialog1", "Dialog2", "Dialog3"}, 0x2C),
	)

	s, err := ParseScenarioBinary(original)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	jsonData, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	compiled, err := CompileScenarioJSON(jsonData, "")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	// Re-parse compiled and compare strings
	wantStrings := []string{"QuestName", "Description", "Dialog1", "Dialog2", "Dialog3"}
	gotStrings := extractStringsFromScenario(t, compiled)
	if len(gotStrings) != len(wantStrings) {
		t.Fatalf("string count: got %d, want %d", len(gotStrings), len(wantStrings))
	}
	for i := range wantStrings {
		if gotStrings[i] != wantStrings[i] {
			t.Errorf("[%d]: got %q, want %q", i, gotStrings[i], wantStrings[i])
		}
	}
}

func TestScenarioRoundTrip_Inline(t *testing.T) {
	original := buildTestScenarioBinary(t,
		buildTestInlineChunk(t, []string{"EpisodeA", "EpisodeB"}),
		nil,
	)

	s, _ := ParseScenarioBinary(original)
	jsonData, _ := json.Marshal(s)
	compiled, err := CompileScenarioJSON(jsonData, "")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	got := extractStringsFromScenario(t, compiled)
	want := []string{"EpisodeA", "EpisodeB"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Errorf("[%d]: got %q, want %q", i, got[i], want[i])
		}
	}
}

func TestScenarioRoundTrip_MetadataPreserved(t *testing.T) {
	// The metadata block must survive parse → JSON → compile unchanged.
	metaBytes := []byte{0x01, 0x02, 0x03, 0x04, 0xFF, 0xFE, 0xFD, 0xFC}
	// Build a chunk with custom metadata and unknown field values by hand.
	var buf bytes.Buffer
	str := []byte("A\x00\xFF")
	totalSize := 8 + len(metaBytes) + len(str)
	buf.WriteByte(0x01)
	buf.WriteByte(0x00)
	buf.WriteByte(byte(totalSize))
	buf.WriteByte(byte(totalSize >> 8))
	buf.WriteByte(0x01) // entry count
	buf.WriteByte(0xAA) // unknown1
	buf.WriteByte(byte(len(metaBytes)))
	buf.WriteByte(0xBB) // unknown2
	buf.Write(metaBytes)
	buf.Write(str)
	c0 := buf.Bytes()

	data := buildTestScenarioBinary(t, c0, nil)
	s, err := ParseScenarioBinary(data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	sh := s.Chunk0.Subheader
	if sh.Type != 0x01 || sh.Unknown1 != 0xAA || sh.Unknown2 != 0xBB {
		t.Errorf("header fields: type=%02X unk1=%02X unk2=%02X", sh.Type, sh.Unknown1, sh.Unknown2)
	}

	// Compile and parse again — metadata must survive
	jsonData, _ := json.Marshal(s)
	compiled, err := CompileScenarioJSON(jsonData, "")
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	s2, err := ParseScenarioBinary(compiled)
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}
	sh2 := s2.Chunk0.Subheader
	if sh2.Metadata != sh.Metadata {
		t.Errorf("metadata changed:\n  before: %s\n   after: %s", sh.Metadata, sh2.Metadata)
	}
	if sh2.Unknown1 != sh.Unknown1 || sh2.Unknown2 != sh.Unknown2 {
		t.Errorf("unknown fields changed: unk1 %02X→%02X  unk2 %02X→%02X",
			sh.Unknown1, sh2.Unknown1, sh.Unknown2, sh2.Unknown2)
	}
}

// ── real-file round-trip tests ────────────────────────────────────────────────

// scenarioBinPath is the relative path from the package to the scenario files.
// These tests are skipped if the directory does not exist (CI without game data).
const scenarioBinPath = "../../bin/scenarios"

func TestScenarioRoundTrip_RealFiles(t *testing.T) {
	samples := []struct {
		name   string
		wantC0 bool // expect chunk0 subheader
		wantC1 bool // expect chunk1 (subheader or JKR)
	}{
		// cat=0 basic quest scenarios (chunk0 subheader, no chunk1)
		{"0_0_0_0_S0_T101_C0", true, false},
		{"0_0_0_0_S1_T101_C0", true, false},
		{"0_0_0_0_S5_T101_C0", true, false},
		// cat=1 GR scenarios (chunk0 subheader, T101 has no chunk1)
		{"1_0_0_0_S0_T101_C0", true, false},
		{"1_0_0_0_S1_T101_C0", true, false},
		// cat=3 item exchange (chunk0 subheader, chunk1 subheader with extra data)
		{"3_0_0_0_S0_T103_C0", true, true},
		// multi-chapter file with chunk1 subheader
		{"0_0_0_0_S0_T103_C0", true, true},
	}

	for _, tc := range samples {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			path := scenarioBinPath + "/" + tc.name + ".bin"
			original, err := os.ReadFile(path)
			if err != nil {
				t.Skipf("scenario file not found (game data not present): %v", err)
			}

			// Parse binary → JSON schema
			parsed, err := ParseScenarioBinary(original)
			if err != nil {
				t.Fatalf("ParseScenarioBinary: %v", err)
			}

			// Verify expected chunk presence
			if tc.wantC0 && (parsed.Chunk0 == nil || parsed.Chunk0.Subheader == nil) {
				t.Error("expected chunk0 subheader")
			}
			if tc.wantC1 && parsed.Chunk1 == nil {
				t.Error("expected chunk1")
			}

			// Marshal to JSON
			jsonData, err := json.Marshal(parsed)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}

			// Compile JSON → binary
			compiled, err := CompileScenarioJSON(jsonData, "")
			if err != nil {
				t.Fatalf("CompileScenarioJSON: %v", err)
			}

			// Re-parse compiled output
			result, err := ParseScenarioBinary(compiled)
			if err != nil {
				t.Fatalf("ParseScenarioBinary on compiled output: %v", err)
			}

			// Verify strings survive round-trip unchanged
			origStrings := extractStringsFromScenario(t, original)
			gotStrings := extractStringsFromScenario(t, compiled)
			if len(gotStrings) != len(origStrings) {
				t.Fatalf("string count changed: %d → %d", len(origStrings), len(gotStrings))
			}
			for i := range origStrings {
				if gotStrings[i] != origStrings[i] {
					t.Errorf("[%d]: %q → %q", i, origStrings[i], gotStrings[i])
				}
			}

			// Verify metadata is preserved byte-for-byte
			if parsed.Chunk0 != nil && parsed.Chunk0.Subheader != nil {
				if result.Chunk0 == nil || result.Chunk0.Subheader == nil {
					t.Fatal("chunk0 subheader lost in round-trip")
				}
				if result.Chunk0.Subheader.Metadata != parsed.Chunk0.Subheader.Metadata {
					t.Errorf("chunk0 metadata changed after round-trip")
				}
			}
			if parsed.Chunk1 != nil && parsed.Chunk1.Subheader != nil {
				if result.Chunk1 == nil || result.Chunk1.Subheader == nil {
					t.Fatal("chunk1 subheader lost in round-trip")
				}
				if result.Chunk1.Subheader.Metadata != parsed.Chunk1.Subheader.Metadata {
					t.Errorf("chunk1 metadata changed after round-trip")
				}
			}
		})
	}
}

// ── Phase C: localized scenario strings (#188) ───────────────────────────────

// TestCompileScenarioJSON_LocalizedStrings exercises the LocalizedString
// schema inside scenario subheader and inline chunks — the same plain-or-map
// extension shipped for quests in phase B.
func TestCompileScenarioJSON_LocalizedStrings(t *testing.T) {
	input := &ScenarioJSON{
		Chunk0: &ScenarioChunk0JSON{
			Subheader: &ScenarioSubheaderJSON{
				Type:     0x01,
				Metadata: "AAAABBBB",
				Strings: []LocalizedString{
					mustLocalized(t, `{"jp":"クエスト","en":"Quest","fr":"Quete"}`),
					mustLocalized(t, `"Plain String"`),
				},
			},
		},
	}
	jsonData, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// English request picks the en variant; the plain string stays plain.
	compiledEN, err := CompileScenarioJSON(jsonData, "en")
	if err != nil {
		t.Fatalf("compile en: %v", err)
	}
	gotEN := extractStringsFromScenario(t, compiledEN)
	wantEN := []string{"Quest", "Plain String"}
	if len(gotEN) != len(wantEN) {
		t.Fatalf("en string count: got %d, want %d", len(gotEN), len(wantEN))
	}
	for i := range wantEN {
		if gotEN[i] != wantEN[i] {
			t.Errorf("en [%d]: got %q, want %q", i, gotEN[i], wantEN[i])
		}
	}

	// Japanese request picks the jp variant; plain still plain.
	compiledJP, err := CompileScenarioJSON(jsonData, "jp")
	if err != nil {
		t.Fatalf("compile jp: %v", err)
	}
	gotJP := extractStringsFromScenario(t, compiledJP)
	wantJP := []string{"クエスト", "Plain String"}
	for i := range wantJP {
		if gotJP[i] != wantJP[i] {
			t.Errorf("jp [%d]: got %q, want %q", i, gotJP[i], wantJP[i])
		}
	}

	// Spanish not provided → falls back to jp (the canonical fallback).
	compiledES, err := CompileScenarioJSON(jsonData, "es")
	if err != nil {
		t.Fatalf("compile es: %v", err)
	}
	gotES := extractStringsFromScenario(t, compiledES)
	if gotES[0] != "クエスト" {
		t.Errorf("es fallback = %q, want jp fallback %q", gotES[0], "クエスト")
	}
}

func mustLocalized(t *testing.T, src string) LocalizedString {
	t.Helper()
	var ls LocalizedString
	if err := json.Unmarshal([]byte(src), &ls); err != nil {
		t.Fatalf("unmarshal %q: %v", src, err)
	}
	return ls
}

// ── lossless round-trip regressions for #40 ──────────────────────────────────

// buildRawScenarioContainer assembles a scenario container without the
// optional trailing chunk2 size field.
func buildRawScenarioContainer(t *testing.T, c0, c1 []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.BigEndian, uint32(len(c0))); err != nil {
		t.Fatal(err)
	}
	if err := binary.Write(&buf, binary.BigEndian, uint32(len(c1))); err != nil {
		t.Fatal(err)
	}
	buf.Write(c0)
	buf.Write(c1)
	return buf.Bytes()
}

// buildRawSubheader constructs a sub-header chunk with explicit header count,
// metadata, string section, and tail.
func buildRawSubheader(t *testing.T, count byte, meta, stringsAndTail []byte) []byte {
	t.Helper()
	totalSize := 8 + len(meta) + len(stringsAndTail)
	var buf bytes.Buffer
	buf.WriteByte(0x01)
	buf.WriteByte(0x00)
	buf.WriteByte(byte(totalSize))
	buf.WriteByte(byte(totalSize >> 8))
	buf.WriteByte(count)
	buf.WriteByte(0x00)
	buf.WriteByte(byte(len(meta)))
	buf.WriteByte(0x00)
	buf.Write(meta)
	buf.Write(stringsAndTail)
	return buf.Bytes()
}

// assertScenarioRoundTrip parses, marshals, compiles and requires the result
// to be byte-identical to the original.
func assertScenarioRoundTrip(t *testing.T, original []byte) *ScenarioJSON {
	t.Helper()
	parsed, err := ParseScenarioBinary(original)
	if err != nil {
		t.Fatalf("ParseScenarioBinary: %v", err)
	}
	jsonData, err := json.Marshal(parsed)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	compiled, err := CompileScenarioJSON(jsonData, "")
	if err != nil {
		t.Fatalf("CompileScenarioJSON: %v", err)
	}
	if !bytes.Equal(original, compiled) {
		t.Fatalf("round trip changed the bytes:\n  original (%d): % x\n  compiled (%d): % x",
			len(original), original, len(compiled), compiled)
	}
	return parsed
}

// TestScenarioRoundTrip_EmptyTrailingString covers the chunk0 case from #40:
// a declared empty trailing string used to be dropped, changing the header
// count from 3 to 2.
func TestScenarioRoundTrip_EmptyTrailingString(t *testing.T) {
	meta := make([]byte, 0x14)
	// "A\0B\0\0" = three entries, the last one empty; then the sentinel.
	body := []byte{'A', 0x00, 'B', 0x00, 0x00, 0xFF}
	c0 := buildRawSubheader(t, 3, meta, body)
	original := buildRawScenarioContainer(t, c0, nil)

	parsed := assertScenarioRoundTrip(t, original)
	if got := len(parsed.Chunk0.Subheader.Strings); got != 3 {
		t.Fatalf("parsed %d strings, want 3 (the empty trailing entry must be kept)", got)
	}
	if parsed.Chunk0.Subheader.Strings[2].Resolve("") != "" {
		t.Errorf("third string = %q, want empty", parsed.Chunk0.Subheader.Strings[2].Resolve(""))
	}
}

// TestScenarioRoundTrip_DeclaredCountExceedsStrings covers retail files that
// declare one more entry than they contain before repeated 0xFF bytes. The
// declared count and the tail must both survive.
func TestScenarioRoundTrip_DeclaredCountExceedsStrings(t *testing.T) {
	meta := make([]byte, 0x14)
	body := []byte{'A', 0x00, 'B', 0x00, 0xFF, 0xFF, 0xFF}
	c0 := buildRawSubheader(t, 3, meta, body)
	original := buildRawScenarioContainer(t, c0, nil)

	parsed := assertScenarioRoundTrip(t, original)
	sh := parsed.Chunk0.Subheader
	if sh.Count != 3 {
		t.Errorf("Count = %d, want 3", sh.Count)
	}
	if len(sh.Strings) != 2 {
		t.Errorf("parsed %d strings, want 2", len(sh.Strings))
	}
}

// TestScenarioRoundTrip_Chunk1DialogTail covers the chunk1 case from #40:
// the NPC dialog script after the sentinel used to be dropped.
func TestScenarioRoundTrip_Chunk1DialogTail(t *testing.T) {
	meta := make([]byte, 0x2C)
	dialog := []byte("Hello@RETURN@MYNAME dialogue department\n")
	body := append([]byte("Keyword\x00"), 0xFF)
	body = append(body, dialog...)
	c1 := buildRawSubheader(t, 1, meta, body)
	original := buildRawScenarioContainer(t, nil, c1)

	parsed := assertScenarioRoundTrip(t, original)
	if parsed.Chunk1.Subheader.Tail == "" {
		t.Fatal("Tail is empty; the dialog script should be preserved")
	}
	// The tail must still contain the dialog verbatim.
	tail, err := base64.StdEncoding.DecodeString(parsed.Chunk1.Subheader.Tail)
	if err != nil {
		t.Fatalf("decode tail: %v", err)
	}
	if !bytes.Contains(tail, dialog) {
		t.Errorf("tail does not contain the dialog: % x", tail)
	}
}

// TestScenarioRoundTrip_InvalidCP932 covers the 9,089 scenarios from #40 whose
// strings contain bytes that do not decode/re-encode as CP932. They are kept
// raw instead of being dropped.
func TestScenarioRoundTrip_InvalidCP932(t *testing.T) {
	meta := make([]byte, 0x14)
	// 0x81 0x20 is an invalid CP932 pair (space is not a valid trail byte).
	body := []byte{0x81, 0x20, 0x00, 0xFF}
	c0 := buildRawSubheader(t, 1, meta, body)
	original := buildRawScenarioContainer(t, c0, nil)

	parsed := assertScenarioRoundTrip(t, original)
	sh := parsed.Chunk0.Subheader
	if len(sh.RawStrings) != 1 || sh.RawStrings[0] == "" {
		t.Fatalf("RawStrings = %v, want one raw entry", sh.RawStrings)
	}
}

// TestScenarioRoundTrip_InlineEmptyAndRaw covers inline chunk0: an empty entry
// was dropped and invalid bytes failed to re-encode.
func TestScenarioRoundTrip_InlineEmptyAndRaw(t *testing.T) {
	// entry 1 = "A", entry 2 = "", entry 3 = invalid CP932 0x81 0x20
	c0 := []byte{0x01, 'A', 0x00, 0x02, 0x00, 0x03, 0x81, 0x20, 0x00}
	original := buildRawScenarioContainer(t, c0, nil)

	parsed := assertScenarioRoundTrip(t, original)
	entries := parsed.Chunk0.Inline
	if len(entries) != 3 {
		t.Fatalf("parsed %d inline entries, want 3", len(entries))
	}
	if entries[1].Text.Resolve("") != "" {
		t.Errorf("entry 2 = %q, want empty", entries[1].Text.Resolve(""))
	}
	if entries[2].Raw == "" {
		t.Error("entry 3 should keep its invalid bytes raw")
	}
}

// TestScenarioRoundTrip_JKRChunk0 covers retail files whose chunk0 is
// JKR-compressed. The old parser treated them as inline and corrupted them.
func TestScenarioRoundTrip_JKRChunk0(t *testing.T) {
	// Only the magic matters to the parser; the payload is served verbatim.
	c0 := []byte{'J', 'K', 'R', 0x1A, 0x08, 0x01, 0x03, 0x00, 0x10, 0, 0, 0, 0x20, 0, 0, 0,
		0, 1, 0x82, 0xC4, 0x82, 0x93, 0x82, 0x94}
	original := buildRawScenarioContainer(t, c0, nil)

	parsed := assertScenarioRoundTrip(t, original)
	if parsed.Chunk0.JKR == nil {
		t.Fatal("chunk0 was not recognised as JKR")
	}
}

// TestScenarioRoundTrip_DeclaredSizeMismatch covers files whose sub-header
// size field is smaller than the actual chunk (seen in retail data).
func TestScenarioRoundTrip_DeclaredSizeMismatch(t *testing.T) {
	meta := make([]byte, 0x14)
	c0 := buildRawSubheader(t, 1, meta, []byte("A\x00\xFF"))
	binary.LittleEndian.PutUint16(c0[2:4], uint16(len(c0)-2)) // declared 2 bytes short
	original := buildRawScenarioContainer(t, c0, nil)

	parsed := assertScenarioRoundTrip(t, original)
	if got := parsed.Chunk0.Subheader.Size; got != uint16(len(c0)-2) {
		t.Errorf("Size = %d, want %d", got, len(c0)-2)
	}
}

// TestScenarioRoundTrip_NoSentinel covers retail files that end after the
// last string without the 0xFF sentinel; the compiler must not add one.
func TestScenarioRoundTrip_NoSentinel(t *testing.T) {
	meta := make([]byte, 0x14)
	// Declared count 3 but only two strings present, and no sentinel.
	c0 := buildRawSubheader(t, 3, meta, []byte("A\x00B\x00"))
	original := buildRawScenarioContainer(t, c0, nil)

	parsed := assertScenarioRoundTrip(t, original)
	sh := parsed.Chunk0.Subheader
	if !sh.NoSentinel {
		t.Error("NoSentinel = false, want true")
	}
	if sh.Count != 3 {
		t.Errorf("Count = %d, want 3", sh.Count)
	}
}
