package channelserver

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"erupe-ce/common/decryption"

	"go.uber.org/zap"
)

// sampleRengokuConfig returns a small but complete RengokuConfig for tests.
// Slot 0 is a two-candidate pool (the client rolls between them); slot 1 is a
// single-candidate pool (fixed spawn).
func sampleRengokuConfig() RengokuConfig {
	pools := [][]SpawnTableConfig{
		{
			{Monster1ID: 101, Monster1Variant: 0, Monster2ID: 102, Monster2Variant: 1,
				StatTable: 3, SpawnWeighting: 10},
			{Monster1ID: 105, Monster1Variant: 1, Monster2ID: 106, Monster2Variant: 0,
				SpawnWeighting: 15},
		},
		{
			{Monster1ID: 103, Monster1Variant: 2, Monster2ID: 104, Monster2Variant: 0,
				SpawnWeighting: 20},
		},
	}
	floors := []FloorConfig{
		{FloorNumber: 1, SpawnTableIndex: 0, PointMulti1: 1.0, PointMulti2: 1.5},
		{FloorNumber: 2, SpawnTableIndex: 1, PointMulti1: 1.2, PointMulti2: 2.0},
		{FloorNumber: 3, SpawnTableIndex: 0, PointMulti1: 1.5, PointMulti2: 2.5, FinalLoop: 1},
	}
	soloFloors := []FloorConfig{
		{FloorNumber: 1, SpawnTableIndex: 0, PointMulti1: 1.0, PointMulti2: 1.5},
		{FloorNumber: 2, SpawnTableIndex: 0, PointMulti1: 1.2, PointMulti2: 2.0},
	}
	return RengokuConfig{
		MultiRoad: RoadConfig{Floors: floors, SpawnPools: pools},
		SoloRoad:  RoadConfig{Floors: soloFloors, SpawnPools: pools[1:]},
	}
}

// TestBuildRengokuBinary_RoundTrip builds a binary from a config and verifies
// that parseRengokuBinary accepts it and reports the expected summary.
func TestBuildRengokuBinary_RoundTrip(t *testing.T) {
	cfg := sampleRengokuConfig()

	bin, err := BuildRengokuBinary(cfg)
	if err != nil {
		t.Fatalf("BuildRengokuBinary: %v", err)
	}

	info, err := parseRengokuBinary(bin)
	if err != nil {
		t.Fatalf("parseRengokuBinary on built binary: %v", err)
	}

	if info.MultiFloors != len(cfg.MultiRoad.Floors) {
		t.Errorf("MultiFloors = %d, want %d", info.MultiFloors, len(cfg.MultiRoad.Floors))
	}
	if info.MultiSpawnTables != len(cfg.MultiRoad.SpawnPools) {
		t.Errorf("MultiSpawnTables = %d, want %d", info.MultiSpawnTables, len(cfg.MultiRoad.SpawnPools))
	}
	if info.SoloFloors != len(cfg.SoloRoad.Floors) {
		t.Errorf("SoloFloors = %d, want %d", info.SoloFloors, len(cfg.SoloRoad.Floors))
	}
	if info.SoloSpawnTables != len(cfg.SoloRoad.SpawnPools) {
		t.Errorf("SoloSpawnTables = %d, want %d", info.SoloSpawnTables, len(cfg.SoloRoad.SpawnPools))
	}
	// Unique monsters: multi pools cover 101,102,105,106,103,104; solo pool
	// (103,104) is a subset → 6 total.
	if info.UniqueMonsters != 6 {
		t.Errorf("UniqueMonsters = %d, want 6", info.UniqueMonsters)
	}
}

// TestBuildRengokuBinary_SpawnCounts is a regression test for #206: the
// candidate count array was left entirely zeroed, which crashes the real
// client on Hunting Road entry. It verifies every slot's count is non-zero,
// and that a multi-candidate pool is laid out contiguously with the right
// count and pointer.
func TestBuildRengokuBinary_SpawnCounts(t *testing.T) {
	cfg := sampleRengokuConfig()

	bin, err := BuildRengokuBinary(cfg)
	if err != nil {
		t.Fatalf("BuildRengokuBinary: %v", err)
	}

	multi, err := readRoadMode(bin, rengokuMultiOffset)
	if err != nil {
		t.Fatalf("readRoadMode(multi): %v", err)
	}

	le := binary.LittleEndian
	for i := uint32(0); i < multi.SpawnTablePtrCount; i++ {
		count := le.Uint32(bin[multi.SpawnCountPtrsPtr+i*4:])
		if count == 0 {
			t.Fatalf("multi slot %d: candidate count is 0 (client would crash on Hunting Road entry)", i)
		}
	}

	// Slot 0 is a 2-candidate pool: verify the count and that both
	// candidates are stored contiguously starting at the slot's pointer.
	wantCount := uint32(len(cfg.MultiRoad.SpawnPools[0]))
	gotCount := le.Uint32(bin[multi.SpawnCountPtrsPtr:])
	if gotCount != wantCount {
		t.Fatalf("multi slot 0 count = %d, want %d", gotCount, wantCount)
	}

	slot0TablePtr := le.Uint32(bin[multi.SpawnTablePtrsPtr:])
	firstMonster := le.Uint32(bin[slot0TablePtr:])
	secondMonster := le.Uint32(bin[slot0TablePtr+spawnTableByteSize:])
	if firstMonster != cfg.MultiRoad.SpawnPools[0][0].Monster1ID {
		t.Errorf("slot 0 candidate 0 Monster1ID = %d, want %d", firstMonster, cfg.MultiRoad.SpawnPools[0][0].Monster1ID)
	}
	if secondMonster != cfg.MultiRoad.SpawnPools[0][1].Monster1ID {
		t.Errorf("slot 0 candidate 1 Monster1ID = %d, want %d", secondMonster, cfg.MultiRoad.SpawnPools[0][1].Monster1ID)
	}
}

// TestBuildRengokuBinary_FloatFields verifies that PointMulti1/2 values
// survive the binary encoding intact.
func TestBuildRengokuBinary_FloatFields(t *testing.T) {
	cfg := RengokuConfig{
		MultiRoad: RoadConfig{
			Floors: []FloorConfig{
				{FloorNumber: 1, SpawnTableIndex: 0, PointMulti1: 1.25, PointMulti2: 3.75},
			},
			SpawnPools: [][]SpawnTableConfig{{{Monster1ID: 1}}},
		},
		SoloRoad: RoadConfig{
			Floors:     []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 0}},
			SpawnPools: [][]SpawnTableConfig{{{Monster1ID: 2}}},
		},
	}

	bin, err := BuildRengokuBinary(cfg)
	if err != nil {
		t.Fatalf("BuildRengokuBinary: %v", err)
	}

	// Re-parse the binary and check that we can read back the float fields.
	// The floor stats for multiDef start at rengokuMinSize (0x44).
	// Layout: floorNumber(4) + spawnTableIndex(4) + unk0(4) + pointMulti1(4) + pointMulti2(4)
	floorBase := rengokuMinSize // 0x44
	pm1Bits := uint32(bin[floorBase+12]) | uint32(bin[floorBase+13])<<8 |
		uint32(bin[floorBase+14])<<16 | uint32(bin[floorBase+15])<<24
	pm2Bits := uint32(bin[floorBase+16]) | uint32(bin[floorBase+17])<<8 |
		uint32(bin[floorBase+18])<<16 | uint32(bin[floorBase+19])<<24

	if got := math.Float32frombits(pm1Bits); got != 1.25 {
		t.Errorf("PointMulti1 = %f, want 1.25", got)
	}
	if got := math.Float32frombits(pm2Bits); got != 3.75 {
		t.Errorf("PointMulti2 = %f, want 3.75", got)
	}
}

// TestBuildRengokuBinary_ValidationErrors verifies that out-of-range
// spawn_table_index values and empty spawn pools are caught before the
// binary is built.
func TestBuildRengokuBinary_ValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		cfg     RengokuConfig
		wantErr string
	}{
		{
			name: "multi_index_out_of_range",
			cfg: RengokuConfig{
				MultiRoad: RoadConfig{
					Floors:     []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 5}},
					SpawnPools: [][]SpawnTableConfig{{{Monster1ID: 1}}},
				},
				SoloRoad: RoadConfig{
					Floors:     []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 0}},
					SpawnPools: [][]SpawnTableConfig{{{Monster1ID: 2}}},
				},
			},
			wantErr: "multi_road",
		},
		{
			name: "solo_index_out_of_range",
			cfg: RengokuConfig{
				MultiRoad: RoadConfig{
					Floors:     []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 0}},
					SpawnPools: [][]SpawnTableConfig{{{Monster1ID: 1}}},
				},
				SoloRoad: RoadConfig{
					Floors:     []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 99}},
					SpawnPools: [][]SpawnTableConfig{{{Monster1ID: 2}}},
				},
			},
			wantErr: "solo_road",
		},
		{
			name: "empty_pool",
			cfg: RengokuConfig{
				MultiRoad: RoadConfig{
					Floors:     []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 0}},
					SpawnPools: [][]SpawnTableConfig{{}},
				},
				SoloRoad: RoadConfig{
					Floors:     []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 0}},
					SpawnPools: [][]SpawnTableConfig{{{Monster1ID: 2}}},
				},
			},
			wantErr: "empty",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := BuildRengokuBinary(tc.cfg)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

// TestLoadRengokuBinary_BinPreferredOverJSON writes both a JSON file and a
// .bin file and verifies that the .bin source is used (consistent with the
// quest and scenario loaders).
func TestLoadRengokuBinary_BinPreferredOverJSON(t *testing.T) {
	dir := t.TempDir()
	logger, _ := zap.NewDevelopment()

	// Write a valid rengoku_data.json (would produce a much larger binary).
	cfg := sampleRengokuConfig()
	jsonBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rengoku_data.json"), jsonBytes, 0644); err != nil {
		t.Fatal(err)
	}

	// Write a minimal valid-magic .bin — should be preferred over JSON.
	binData := make([]byte, 16) // 16-byte ECD header, zero payload
	binData[0], binData[1], binData[2], binData[3] = 0x65, 0x63, 0x64, 0x1A
	if err := os.WriteFile(filepath.Join(dir, "rengoku_data.bin"), binData, 0644); err != nil {
		t.Fatal(err)
	}

	result := loadRengokuBinary(dir, logger)
	if result == nil {
		t.Fatal("expected non-nil result")
	}
	// The JSON-built binary would be much larger; 16 bytes confirms .bin was used.
	if len(result) != 16 {
		t.Errorf("result is %d bytes — looks like JSON was used instead of .bin", len(result))
	}
}

// TestLoadRengokuBinary_JSONFallbackWhenNoBin verifies that when no .bin file
// is present, loadRengokuBinary falls back to rengoku_data.json.
func TestLoadRengokuBinary_JSONFallbackWhenNoBin(t *testing.T) {
	dir := t.TempDir()
	logger, _ := zap.NewDevelopment()

	cfg := sampleRengokuConfig()
	jsonBytes, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rengoku_data.json"), jsonBytes, 0644); err != nil {
		t.Fatal(err)
	}

	result := loadRengokuBinary(dir, logger)
	if result == nil {
		t.Fatal("expected fallback to JSON, got nil")
	}
	// JSON-built result is much larger than 16 bytes.
	if len(result) <= 16 {
		t.Errorf("result is %d bytes — JSON fallback likely did not run", len(result))
	}
}

// legacyRengokuConfig returns a config using the pre-#206 flat spawn_tables
// schema, as found in existing rengoku_data.json files and binsync manifests.
func legacyRengokuConfig() RengokuConfig {
	return RengokuConfig{
		MultiRoad: RoadConfig{
			Floors: []FloorConfig{
				{FloorNumber: 1, SpawnTableIndex: 0},
				{FloorNumber: 2, SpawnTableIndex: 1, FinalLoop: 1},
			},
			SpawnTables: []SpawnTableConfig{
				{Monster1ID: 11, Monster2ID: 12, SpawnWeighting: 10},
				{Monster1ID: 13, Monster2ID: 14, SpawnWeighting: 20},
			},
		},
		SoloRoad: RoadConfig{
			Floors:      []FloorConfig{{FloorNumber: 1, SpawnTableIndex: 0}},
			SpawnTables: []SpawnTableConfig{{Monster1ID: 21, Monster2ID: 22}},
		},
	}
}

// TestBuildRengokuBinary_LegacySpawnTables verifies that the old flat schema
// still builds, with one candidate per slot (count 1) instead of the zeroed
// array that crashed the client on Hunting Road entry (#30).
func TestBuildRengokuBinary_LegacySpawnTables(t *testing.T) {
	cfg := legacyRengokuConfig()

	bin, err := BuildRengokuBinary(cfg)
	if err != nil {
		t.Fatalf("BuildRengokuBinary: %v", err)
	}
	if _, err := parseRengokuBinary(bin); err != nil {
		t.Fatalf("parseRengokuBinary: %v", err)
	}

	multi, err := readRoadMode(bin, rengokuMultiOffset)
	if err != nil {
		t.Fatalf("readRoadMode(multi): %v", err)
	}
	if got, want := multi.SpawnTablePtrCount, uint32(len(cfg.MultiRoad.SpawnTables)); got != want {
		t.Fatalf("multi slots = %d, want %d", got, want)
	}
	for i := uint32(0); i < multi.SpawnTablePtrCount; i++ {
		if got := binary.LittleEndian.Uint32(bin[multi.SpawnCountPtrsPtr+i*4:]); got != 1 {
			t.Errorf("multi slot %d count = %d, want 1", i, got)
		}
	}
}

// TestLoadRengokuBinary_JSONIsCompressedAndCounted covers both schemas end to
// end: the JSON fallback must serve ECD(JKR3(raw)), and every spawn slot must
// carry a non-zero candidate count. The old test only checked the file size,
// which passed even though the served bytes were not compressed (#30).
func TestLoadRengokuBinary_JSONIsCompressedAndCounted(t *testing.T) {
	cases := []struct {
		name       string
		cfg        RengokuConfig
		wantCounts []uint32
	}{
		{"spawn_pools", sampleRengokuConfig(), []uint32{2, 1}},
		{"legacy_spawn_tables", legacyRengokuConfig(), []uint32{1, 1}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			logger := zap.NewNop()

			jsonBytes, err := json.Marshal(tc.cfg)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "rengoku_data.json"), jsonBytes, 0644); err != nil {
				t.Fatal(err)
			}

			served := loadRengokuBinary(dir, logger)
			if served == nil {
				t.Fatal("loadRengokuBinary returned nil")
			}

			raw, err := decryption.DecodeECD(served)
			if err != nil {
				t.Fatalf("DecodeECD: %v", err)
			}
			if len(raw) < 16 || binary.LittleEndian.Uint32(raw[:4]) != 0x1A524B4A {
				t.Fatalf("served payload is not JKR-compressed (first bytes % X)", raw[:min(8, len(raw))])
			}
			if got := binary.LittleEndian.Uint16(raw[6:8]); got != 3 {
				t.Errorf("JKR type = %d, want 3 (LZ)", got)
			}

			unpacked := decryption.UnpackSimple(raw)
			want, err := BuildRengokuBinary(tc.cfg)
			if err != nil {
				t.Fatalf("BuildRengokuBinary: %v", err)
			}
			if !bytes.Equal(unpacked, want) {
				t.Fatalf("served payload decompresses to %d bytes, want %d (raw build)", len(unpacked), len(want))
			}
			if _, err := parseRengokuBinary(unpacked); err != nil {
				t.Fatalf("parseRengokuBinary on served payload: %v", err)
			}

			multi, err := readRoadMode(unpacked, rengokuMultiOffset)
			if err != nil {
				t.Fatalf("readRoadMode(multi): %v", err)
			}
			for i, wantCount := range tc.wantCounts {
				got := binary.LittleEndian.Uint32(unpacked[multi.SpawnCountPtrsPtr+uint32(i)*4:])
				if got != wantCount {
					t.Errorf("multi slot %d count = %d, want %d", i, got, wantCount)
				}
			}
		})
	}
}
