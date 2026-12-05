package channelserver

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"

	"erupe-ce/common/stringsupport"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/transform"
)

// ── Constants ─────────────────────────────────────────────────────────────────

// jkrMagic is the little-endian magic number at the start of a JKR-compressed
// blob: bytes 0x4A 0x4B 0x52 0x1A ('J','K','R',0x1A).
const jkrMagic uint32 = 0x1A524B4A

// scenarioChunkSizeLimit is the maximum byte length the client accepts for any
// single chunk (chunk0, chunk1, or chunk2). Confirmed from the client's response
// handler (FUN_11525c60 in mhfo-hd.dll): chunks larger than this are silently
// discarded, so the server must never serve a chunk exceeding this limit.
const scenarioChunkSizeLimit = 0x8000

// ── JSON schema types ────────────────────────────────────────────────────────

// ScenarioJSON is the open, human-editable representation of a scenario .bin file.
// Strings are stored as UTF-8; the compiler converts to/from Shift-JIS.
//
// Container layout (big-endian sizes):
//
//	@0x00: u32 BE  chunk0_size
//	@0x04: u32 BE  chunk1_size
//	       [chunk0_data]
//	       [chunk1_data]
//	       u32 BE  chunk2_size  (only present when non-zero)
//	       [chunk2_data]
//
// Each chunk must not exceed scenarioChunkSizeLimit bytes.
type ScenarioJSON struct {
	// Chunk0 holds quest name/description data (sub-header or inline format).
	Chunk0 *ScenarioChunk0JSON `json:"chunk0,omitempty"`
	// Chunk1 holds NPC dialog data (sub-header format or raw JKR blob).
	Chunk1 *ScenarioChunk1JSON `json:"chunk1,omitempty"`
	// Chunk2 holds JKR-compressed menu/title data.
	Chunk2 *ScenarioRawChunkJSON `json:"chunk2,omitempty"`
}

// ScenarioChunk0JSON represents chunk0, which is a sub-header, inline, or
// JKR-compressed chunk. Exactly one of Subheader/Inline/JKR is non-nil.
type ScenarioChunk0JSON struct {
	Subheader *ScenarioSubheaderJSON `json:"subheader,omitempty"`
	Inline    []ScenarioInlineEntry  `json:"inline,omitempty"`
	JKR       *ScenarioRawChunkJSON  `json:"jkr,omitempty"`
}

// ScenarioChunk1JSON represents chunk1, which is either sub-header or raw JKR.
// Exactly one of Subheader/JKR is non-nil.
type ScenarioChunk1JSON struct {
	Subheader *ScenarioSubheaderJSON `json:"subheader,omitempty"`
	JKR       *ScenarioRawChunkJSON  `json:"jkr,omitempty"`
}

// ScenarioSubheaderJSON represents a chunk in sub-header format.
//
// Sub-header binary layout (8 bytes, little-endian where applicable):
//
//	@0: u8   Type     (usually 0x01; the client treats this as a compound-container tag)
//	@1: u8   0x00     (pad; must be 0x00 — used by the server to detect this format vs inline)
//	@2: u16  Size     (total chunk size including this header, LE)
//	@4: u8   Count    (number of string entries)
//	@5: u8   Unknown1 (purpose unconfirmed; preserved round-trip)
//	@6: u8   MetaSize (byte length of the metadata block; 0x14 for chunk0, 0x2C for chunk1)
//	@7: u8   Unknown2 (purpose unconfirmed; preserved round-trip)
//	[MetaSize bytes: opaque metadata — see docs/scenario-format.md for field breakdown]
//	[null-terminated Shift-JIS strings, one per entry]
//	[0xFF end-of-strings sentinel]
//
// Chunk0 metadata (MetaSize=0x14, 10×u16 LE):
//
//	m[0]=CategoryID  m[1]=MainID  m[2]=0  m[3]=0  m[4]=0
//	m[5]=str0_len    m[6]=SceneRef (MainID when cat=0, 0xFFFF otherwise)
//	m[7..9]: not read by the client parser (FUN_1080d310 in mhfo-hd.dll)
//
// Chunk1 metadata (MetaSize=0x2C, 22×u16 LE):
//
//	m[8..17] are interpreted as signed offsets by the client (FUN_1080d3b0):
//	  negative → (~value) + dialog_base  (into post-0xFF dialog script)
//	  non-negative → value + strings_base (into strings section)
//	m[18..19] are read as individual bytes, not u16 pairs.
type ScenarioSubheaderJSON struct {
	// Type is the chunk type byte (almost always 0x01).
	Type uint8 `json:"type"`
	// Unknown1 is the byte at sub-header offset 5. Purpose not confirmed;
	// always 0x00 in observed files.
	Unknown1 uint8 `json:"unknown1"`
	// Unknown2 is the byte at sub-header offset 7. Purpose not confirmed;
	// always 0x00 in observed files.
	Unknown2 uint8 `json:"unknown2"`
	// Metadata is the opaque metadata block, base64-encoded.
	// It is preserved verbatim so the client receives correct values for all
	// fields, including those the server does not need to interpret.
	// For chunk0, the client only reads m[0]–m[6]; m[7]–m[9] are ignored.
	Metadata string `json:"metadata"`
	// Strings contains the human-editable text. Each entry accepts either a
	// plain UTF-8 string (backwards compatible, single-language) or a
	// language-keyed object; see LocalizedString. The compiler converts the
	// resolved value for the current session's language to null-terminated
	// CP932 on the wire.
	Strings []LocalizedString `json:"strings"`

	// RawStrings is parallel to Strings. An entry is set (base64 of the
	// original bytes) when the decoded text would not re-encode to the same
	// CP932 bytes — invalid sequences, or characters the encoder normalizes.
	// Raw entries win on compile, so those strings round-trip exactly instead
	// of being dropped or rewritten. Omitted entirely when every string is
	// encodable.
	RawStrings []string `json:"raw_strings,omitempty"`

	// Tail is everything after the last string, base64-encoded: the 0xFF
	// end-of-strings sentinel (repeated in some files), any padding, and the
	// rest of the chunk. Chunk1 keeps its NPC dialog script there and the
	// metadata offsets point into it; chunk0 usually has only the sentinel.
	// Preserved verbatim so the dialog is not lost.
	Tail string `json:"tail,omitempty"`

	// NoSentinel is set when the chunk has no bytes after the last string at
	// all. A few retail files omit the 0xFF sentinel; the compiler must not
	// add one back. Tail is then empty as well.
	NoSentinel bool `json:"no_sentinel,omitempty"`

	// Count is the entry count stored in the sub-header. It is only set when
	// it differs from len(Strings): retail files occasionally declare more
	// entries than are actually present before the sentinel (typically one
	// missing trailing entry). Preserving the declared value keeps the header
	// byte identical while Tail keeps the rest of the bytes.
	Count uint8 `json:"count,omitempty"`

	// Size is the u16 size field stored in the sub-header. It is only set when
	// it differs from the actual chunk length: a few retail files declare two
	// bytes less than they contain. Preserved so the header stays identical.
	Size uint16 `json:"size,omitempty"`
}

// ScenarioInlineEntry is one entry in an inline-format chunk0.
// Format on wire: {u8 index}{Shift-JIS string}{0x00}.
//
// Text accepts either a plain string or a language-keyed object; see
// LocalizedString.
type ScenarioInlineEntry struct {
	Index uint8           `json:"index"`
	Text  LocalizedString `json:"text"`
	// Raw is the original string bytes (base64, without the null terminator)
	// when they would not re-encode identically; it wins on compile.
	Raw string `json:"raw,omitempty"`
}

// ScenarioRawChunkJSON stores a JKR-compressed chunk as its raw compressed bytes.
// The data is served to the client as-is; the format of the decompressed content
// is not yet fully documented.
type ScenarioRawChunkJSON struct {
	// Data is the raw JKR-compressed bytes, base64-encoded.
	Data string `json:"data"`
}

// ── Parse: binary → JSON ─────────────────────────────────────────────────────

// ParseScenarioBinary reads a scenario .bin file and returns a ScenarioJSON
// suitable for editing and re-compilation with CompileScenarioJSON.
func ParseScenarioBinary(data []byte) (*ScenarioJSON, error) {
	if len(data) < 8 {
		return nil, fmt.Errorf("scenario data too short: %d bytes", len(data))
	}

	c0Size := int(binary.BigEndian.Uint32(data[0:4]))
	c1Size := int(binary.BigEndian.Uint32(data[4:8]))

	result := &ScenarioJSON{}

	// Chunk0
	c0Off := 8
	if c0Size > 0 {
		if c0Off+c0Size > len(data) {
			return nil, fmt.Errorf("chunk0 size %d overruns data at offset %d", c0Size, c0Off)
		}
		chunk0, err := parseScenarioChunk0(data[c0Off : c0Off+c0Size])
		if err != nil {
			return nil, fmt.Errorf("chunk0: %w", err)
		}
		result.Chunk0 = chunk0
	}

	// Chunk1
	c1Off := c0Off + c0Size
	if c1Size > 0 {
		if c1Off+c1Size > len(data) {
			return nil, fmt.Errorf("chunk1 size %d overruns data at offset %d", c1Size, c1Off)
		}
		chunk1, err := parseScenarioChunk1(data[c1Off : c1Off+c1Size])
		if err != nil {
			return nil, fmt.Errorf("chunk1: %w", err)
		}
		result.Chunk1 = chunk1
	}

	// Chunk2 (preceded by its own 4-byte size field)
	c2HdrOff := c1Off + c1Size
	if c2HdrOff+4 <= len(data) {
		c2Size := int(binary.BigEndian.Uint32(data[c2HdrOff : c2HdrOff+4]))
		if c2Size > 0 {
			c2DataOff := c2HdrOff + 4
			if c2DataOff+c2Size > len(data) {
				return nil, fmt.Errorf("chunk2 size %d overruns data at offset %d", c2Size, c2DataOff)
			}
			result.Chunk2 = &ScenarioRawChunkJSON{
				Data: base64.StdEncoding.EncodeToString(data[c2DataOff : c2DataOff+c2Size]),
			}
		} else {
			// A zero size field with no data is still four bytes on disk;
			// keep it so the container round-trips byte for byte.
			result.Chunk2 = &ScenarioRawChunkJSON{}
		}
	}

	return result, nil
}

// parseScenarioChunk0 auto-detects JKR, sub-header, or inline format.
// JKR chunks start with the same magic as chunk1. Otherwise the second byte
// being 0x00 is the pad byte in sub-headers; non-zero means inline.
func parseScenarioChunk0(data []byte) (*ScenarioChunk0JSON, error) {
	if len(data) >= 4 && binary.LittleEndian.Uint32(data[0:4]) == jkrMagic {
		return &ScenarioChunk0JSON{
			JKR: &ScenarioRawChunkJSON{
				Data: base64.StdEncoding.EncodeToString(data),
			},
		}, nil
	}
	if len(data) < 2 {
		return &ScenarioChunk0JSON{}, nil
	}
	if data[1] == 0x00 {
		sh, err := parseScenarioSubheader(data)
		if err != nil {
			return nil, err
		}
		return &ScenarioChunk0JSON{Subheader: sh}, nil
	}
	entries, err := parseScenarioInline(data)
	if err != nil {
		return nil, err
	}
	return &ScenarioChunk0JSON{Inline: entries}, nil
}

// parseScenarioChunk1 parses chunk1 as JKR or sub-header depending on magic bytes.
// JKR-compressed chunks start with the magic 'J','K','R',0x1A (LE u32 = jkrMagic).
func parseScenarioChunk1(data []byte) (*ScenarioChunk1JSON, error) {
	if len(data) >= 4 && binary.LittleEndian.Uint32(data[0:4]) == jkrMagic {
		return &ScenarioChunk1JSON{
			JKR: &ScenarioRawChunkJSON{
				Data: base64.StdEncoding.EncodeToString(data),
			},
		}, nil
	}
	sh, err := parseScenarioSubheader(data)
	if err != nil {
		return nil, err
	}
	return &ScenarioChunk1JSON{Subheader: sh}, nil
}

// parseScenarioSubheader parses the 8-byte sub-header + metadata + strings.
func parseScenarioSubheader(data []byte) (*ScenarioSubheaderJSON, error) {
	if len(data) < 8 {
		return nil, fmt.Errorf("sub-header chunk too short: %d bytes", len(data))
	}

	// 8-byte sub-header fields:
	chunkType := data[0] // @0: chunk type (0x01 = compound container)
	// data[1]                 // @1: pad 0x00 (format detector; not stored)
	// data[2:4]               // @2: u16 LE total size (recomputed on compile)
	entryCount := int(data[4]) // @4: number of string entries
	unknown1 := data[5]        // @5: purpose unknown; always 0x00 in observed files
	metaSize := int(data[6])   // @6: byte length of metadata block (0x14=C0, 0x2C=C1)
	unknown2 := data[7]        // @7: purpose unknown; always 0x00 in observed files

	metaEnd := 8 + metaSize
	if metaEnd > len(data) {
		return nil, fmt.Errorf("metadata block (size %d) overruns chunk (len %d)", metaSize, len(data))
	}

	metadata := base64.StdEncoding.EncodeToString(data[8:metaEnd])

	plainStrings, rawStrings, tail, err := scenarioReadStrings(data, metaEnd, entryCount)
	if err != nil {
		return nil, err
	}
	// Binary carries a single language — wrap as plain LocalizedStrings so
	// round-tripping emits the same bytes.
	localized := make([]LocalizedString, len(plainStrings))
	for i, s := range plainStrings {
		localized[i] = NewLocalizedPlain(s)
	}

	sh := &ScenarioSubheaderJSON{
		Type:       chunkType,
		Unknown1:   unknown1,
		Unknown2:   unknown2,
		Metadata:   metadata,
		Strings:    localized,
		RawStrings: rawStrings,
	}
	// A tail that is only the end-of-strings sentinel is the default; omit it
	// so ordinary files stay readable. A chunk with no tail at all is flagged
	// so the compiler does not add a sentinel the original lacked.
	switch {
	case len(tail) == 0:
		sh.NoSentinel = true
	case !bytes.Equal(tail, []byte{0xFF}):
		sh.Tail = base64.StdEncoding.EncodeToString(tail)
	}
	if entryCount != len(localized) {
		sh.Count = uint8(entryCount)
	}
	if declared := int(binary.LittleEndian.Uint16(data[2:4])); declared != len(data) {
		sh.Size = uint16(declared)
	}
	return sh, nil
}

// parseScenarioInline parses chunk0 inline format: {u8 index}{CP932 string}{0x00}.
func parseScenarioInline(data []byte) ([]ScenarioInlineEntry, error) {
	var result []ScenarioInlineEntry
	pos := 0
	for pos < len(data) {
		if data[pos] == 0x00 {
			pos++ // padding between entries
			continue
		}
		idx := data[pos]
		pos++
		end := pos
		for end < len(data) && data[end] != 0x00 {
			end++
		}
		if end >= len(data) {
			// Unterminated final entry: leave it out rather than invent a
			// terminator the original did not have.
			break
		}
		raw := data[pos:end]
		text, ok := scenarioStringRoundTrips(raw)
		entry := ScenarioInlineEntry{Index: idx, Text: NewLocalizedPlain(text)}
		if !ok {
			entry.Raw = base64.StdEncoding.EncodeToString(raw)
		}
		result = append(result, entry)
		pos = end + 1 // skip null terminator
	}
	return result, nil
}

// scenarioReadStrings reads exactly count null-terminated CP932 strings from
// offset start. Unlike the old scanner it keeps empty entries (a declared
// empty trailing string is a real entry), and preserves any bytes that do not
// re-encode identically as base64 (RawStrings), so the round trip is lossless.
//
// tail is everything after the last string, including the 0xFF end-of-strings
// sentinel and any dialog script or padding that follows it. That is where
// chunk1 keeps its NPC dialog, which the old parser dropped.
func scenarioReadStrings(data []byte, start, count int) (texts []string, raws []string, tail []byte, err error) {
	if count < 0 {
		count = 0
	}
	pos := start
	for i := 0; i < count; i++ {
		if pos >= len(data) || data[pos] == 0xFF {
			// Declared count exceeds the strings actually present (retail
			// files sometimes declare one more than they contain). Stop; the
			// declared count is preserved by the caller and the rest of the
			// chunk becomes Tail.
			break
		}
		end := pos
		for end < len(data) && data[end] != 0x00 {
			end++
		}
		if end >= len(data) {
			// Unterminated remainder: leave it in Tail so it survives.
			break
		}
		raw := data[pos:end]
		text, ok := scenarioStringRoundTrips(raw)
		texts = append(texts, text)
		raws = append(raws, "")
		if !ok {
			raws[len(raws)-1] = base64.StdEncoding.EncodeToString(raw)
		}
		pos = end + 1
	}
	if pos > len(data) {
		pos = len(data)
	}
	raws = compactRawStrings(raws)
	return texts, raws, data[pos:], nil
}

// scenarioStringRoundTrips decodes raw CP932 bytes and reports whether
// re-encoding the result reproduces them exactly. Invalid sequences and
// characters the encoder normalizes report false, so the caller keeps raw.
func scenarioStringRoundTrips(raw []byte) (string, bool) {
	if len(raw) == 0 {
		return "", true
	}
	text, err := scenarioDecodeShiftJIS(raw)
	if err != nil {
		return "", false
	}
	if !bytes.Equal(stringsupport.UTF8ToSJIS(text), raw) {
		return text, false
	}
	return text, true
}

// compactRawStrings drops the slice when no entry needed raw bytes, keeping
// the common JSON free of a parallel array of empty strings.
func compactRawStrings(raws []string) []string {
	for _, r := range raws {
		if r != "" {
			return raws
		}
	}
	return nil
}

// ── Compile: JSON → binary ───────────────────────────────────────────────────

// CompileScenarioJSON parses jsonData and compiles it to MHF scenario binary
// format for the given language. Phase B of #188 added the lang parameter so
// per-session scenarios can ship localized text without affecting callers
// holding single-language JSON files.
func CompileScenarioJSON(jsonData []byte, lang string) ([]byte, error) {
	var s ScenarioJSON
	if err := json.Unmarshal(jsonData, &s); err != nil {
		return nil, fmt.Errorf("unmarshal scenario JSON: %w", err)
	}
	return compileScenario(&s, lang)
}

func compileScenario(s *ScenarioJSON, lang string) ([]byte, error) {
	var chunk0, chunk1, chunk2 []byte
	var err error

	if s.Chunk0 != nil {
		chunk0, err = compileScenarioChunk0(s.Chunk0, lang)
		if err != nil {
			return nil, fmt.Errorf("chunk0: %w", err)
		}
	}
	if s.Chunk1 != nil {
		chunk1, err = compileScenarioChunk1(s.Chunk1, lang)
		if err != nil {
			return nil, fmt.Errorf("chunk1: %w", err)
		}
	}
	if s.Chunk2 != nil {
		chunk2, err = compileScenarioRawChunk(s.Chunk2)
		if err != nil {
			return nil, fmt.Errorf("chunk2: %w", err)
		}
	}

	for i, chunk := range [][]byte{chunk0, chunk1, chunk2} {
		if len(chunk) > scenarioChunkSizeLimit {
			return nil, fmt.Errorf("chunk%d size %d exceeds client limit of %d bytes", i, len(chunk), scenarioChunkSizeLimit)
		}
	}

	var buf bytes.Buffer
	// Container header: c0_size, c1_size (big-endian u32)
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(chunk0)))
	_ = binary.Write(&buf, binary.BigEndian, uint32(len(chunk1)))
	buf.Write(chunk0)
	buf.Write(chunk1)
	// Chunk2 is preceded by its own size field. A non-nil empty chunk2 means
	// the original carried a zero size field, which is preserved.
	if s.Chunk2 != nil {
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(chunk2)))
		buf.Write(chunk2)
	}

	return buf.Bytes(), nil
}

func compileScenarioChunk0(c *ScenarioChunk0JSON, lang string) ([]byte, error) {
	if c.JKR != nil {
		return compileScenarioRawChunk(c.JKR)
	}
	if c.Subheader != nil {
		return compileScenarioSubheader(c.Subheader, lang)
	}
	return compileScenarioInline(c.Inline, lang)
}

func compileScenarioChunk1(c *ScenarioChunk1JSON, lang string) ([]byte, error) {
	if c.JKR != nil {
		return compileScenarioRawChunk(c.JKR)
	}
	if c.Subheader != nil {
		return compileScenarioSubheader(c.Subheader, lang)
	}
	return nil, nil
}

// compileScenarioSubheader builds the binary sub-header chunk:
// [8-byte header][metadata][null-terminated CP932 strings][tail]
//
// tail includes the 0xFF end-of-strings sentinel and anything after it
// (chunk1's dialog script). Old JSON without a tail gets the sentinel.
func compileScenarioSubheader(sh *ScenarioSubheaderJSON, lang string) ([]byte, error) {
	meta, err := base64.StdEncoding.DecodeString(sh.Metadata)
	if err != nil {
		return nil, fmt.Errorf("decode metadata base64: %w", err)
	}

	present := len(sh.Strings)
	if len(sh.RawStrings) > present {
		present = len(sh.RawStrings)
	}

	var strBuf bytes.Buffer
	for i := 0; i < present; i++ {
		if i < len(sh.RawStrings) && sh.RawStrings[i] != "" {
			raw, err := base64.StdEncoding.DecodeString(sh.RawStrings[i])
			if err != nil {
				return nil, fmt.Errorf("decode raw string %d base64: %w", i, err)
			}
			strBuf.Write(raw)
			strBuf.WriteByte(0x00)
			continue
		}
		text := ""
		if i < len(sh.Strings) {
			text = sh.Strings[i].Resolve(lang)
		}
		sjis, err := scenarioEncodeShiftJIS(text)
		if err != nil {
			return nil, err
		}
		strBuf.Write(sjis) // includes null terminator
	}

	switch {
	case sh.NoSentinel:
		// The original chunk ended after the last string; add nothing.
	case sh.Tail != "":
		tail, err := base64.StdEncoding.DecodeString(sh.Tail)
		if err != nil {
			return nil, fmt.Errorf("decode tail base64: %w", err)
		}
		strBuf.Write(tail)
	default:
		strBuf.WriteByte(0xFF) // end-of-strings sentinel
	}

	// Total size = 8-byte header + metadata + strings + tail
	totalSize := 8 + len(meta) + strBuf.Len()

	entryCount := present
	if sh.Count != 0 {
		entryCount = int(sh.Count)
	}
	declaredSize := totalSize
	if sh.Size != 0 {
		declaredSize = int(sh.Size)
	}

	var buf bytes.Buffer
	buf.WriteByte(sh.Type)
	buf.WriteByte(0x00) // pad (format detector)
	// u16 LE total size
	buf.WriteByte(byte(declaredSize))
	buf.WriteByte(byte(declaredSize >> 8))
	buf.WriteByte(byte(entryCount))
	buf.WriteByte(sh.Unknown1)
	buf.WriteByte(byte(len(meta))) // metadata total size
	buf.WriteByte(sh.Unknown2)
	buf.Write(meta)
	buf.Write(strBuf.Bytes())

	return buf.Bytes(), nil
}

// compileScenarioInline builds the inline-format chunk0 bytes.
func compileScenarioInline(entries []ScenarioInlineEntry, lang string) ([]byte, error) {
	var buf bytes.Buffer
	for _, e := range entries {
		buf.WriteByte(e.Index)
		if e.Raw != "" {
			raw, err := base64.StdEncoding.DecodeString(e.Raw)
			if err != nil {
				return nil, fmt.Errorf("decode inline raw string base64: %w", err)
			}
			buf.Write(raw)
			buf.WriteByte(0x00)
			continue
		}
		sjis, err := scenarioEncodeShiftJIS(e.Text.Resolve(lang))
		if err != nil {
			return nil, err
		}
		buf.Write(sjis) // includes null terminator
	}
	return buf.Bytes(), nil
}

// compileScenarioRawChunk decodes the base64 raw chunk bytes.
// These are served to the client as-is (no re-compression).
func compileScenarioRawChunk(rc *ScenarioRawChunkJSON) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(rc.Data)
	if err != nil {
		return nil, fmt.Errorf("decode raw chunk base64: %w", err)
	}
	return data, nil
}

// ── String helpers ───────────────────────────────────────────────────────────

// scenarioDecodeShiftJIS converts a raw Shift-JIS byte slice to UTF-8 string.
func scenarioDecodeShiftJIS(b []byte) (string, error) {
	dec := japanese.ShiftJIS.NewDecoder()
	out, _, err := transform.Bytes(dec, b)
	if err != nil {
		return "", fmt.Errorf("shift-jis decode: %w", err)
	}
	return string(out), nil
}

// scenarioEncodeShiftJIS converts a UTF-8 string to a null-terminated Shift-JIS
// byte slice. Accented Latin characters are transliterated to ASCII.
func scenarioEncodeShiftJIS(s string) ([]byte, error) {
	return append(stringsupport.UTF8ToSJIS(s), 0x00), nil
}
