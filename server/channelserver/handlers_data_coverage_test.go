package channelserver

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
	"erupe-ce/server/channelserver/compression/nullcomp"
)

// covCSaveRepo records atomic saves and can fail them or the name update.
type covCSaveRepo struct {
	*mockCharacterRepo
	atomic    []SaveAtomicParams
	atomicErr error
	nameErr   error
	savedName string
}

func (m *covCSaveRepo) SaveCharacterDataAtomic(p SaveAtomicParams) error {
	m.atomic = append(m.atomic, p)
	return m.atomicErr
}

func (m *covCSaveRepo) SaveString(id uint32, col string, v string) error {
	if col == "name" {
		m.savedName = v
	}
	if m.nameErr != nil {
		return m.nameErr
	}
	return m.mockCharacterRepo.SaveString(id, col, v)
}

const covCSaveSize = 150000

func covCSaveBlob(name string, mutate func([]byte)) []byte {
	data := make([]byte, covCSaveSize)
	copy(data[saveFieldNameOffset:], name+"\x00")
	if mutate != nil {
		mutate(data)
	}
	return data
}

func covCSaveServer(t *testing.T, stored []byte, isNew bool) (*Server, *covCSaveRepo) {
	t.Helper()
	server := createMockServer()
	server.erupeConfig.RealClientMode = cfg.ZZ
	repo := &covCSaveRepo{mockCharacterRepo: newMockCharacterRepo()}
	if stored != nil {
		comp, err := nullcomp.Compress(stored)
		if err != nil {
			t.Fatal(err)
		}
		repo.loadSaveDataData = comp
	}
	repo.loadSaveDataID = 1
	repo.loadSaveDataName = "Hunter"
	repo.loadSaveDataNew = isNew
	server.charRepo = repo
	return server, repo
}

func covCCompress(t *testing.T, data []byte) []byte {
	t.Helper()
	comp, err := nullcomp.Compress(data)
	if err != nil {
		t.Fatal(err)
	}
	return comp
}

func TestCovC_Savedata_LoadError(t *testing.T) {
	server, repo := covCSaveServer(t, nil, false)
	repo.loadSaveDataErr = errNotFound
	s := createMockSession(1, server)
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 1, RawDataPayload: []byte{1}})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("ack = %+v", ack)
	}
}

func TestCovC_Savedata_DecompressErrors(t *testing.T) {
	for _, saveType := range []uint8{0, 1} {
		server, repo := covCSaveServer(t, covCSaveBlob("Hunter", nil), false)
		s := createMockSession(1, server)
		s.Name = "Hunter"
		// An empty payload cannot even yield the 16-byte header.
		handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 2, SaveType: saveType, RawDataPayload: []byte{}})
		if ack := readAck(t, s); ack.ErrorCode != 1 {
			t.Errorf("type %d ack = %+v", saveType, ack)
		}
		if len(repo.atomic) != 0 {
			t.Errorf("type %d saved despite error", saveType)
		}
	}
}

func TestCovC_Savedata_DiffApplied(t *testing.T) {
	server, repo := covCSaveServer(t, covCSaveBlob("Hunter", nil), false)
	s := createMockSession(1, server)
	s.Name = "Hunter"
	// match 201 -> offset 200, then 1 differing byte 'X'; six no-op pairs and
	// a trailing count pad the diff to the 16 bytes nullcomp needs.
	diff := []byte{201, 2, 'X', 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 3, SaveType: 1, RawDataPayload: diff})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Fatalf("ack = %+v", ack)
	}
	if len(repo.atomic) != 1 {
		t.Fatalf("atomic saves = %d", len(repo.atomic))
	}
	saved, err := nullcomp.Decompress(repo.atomic[0].CompSave)
	if err != nil {
		t.Fatal(err)
	}
	if saved[200] != 'X' {
		t.Errorf("byte 200 = %q, want X", saved[200])
	}
	if repo.savedName != "Hunter" {
		t.Errorf("saved name = %q", repo.savedName)
	}
}

func TestCovC_Savedata_DiffError(t *testing.T) {
	server, repo := covCSaveServer(t, covCSaveBlob("Hunter", nil), false)
	s := createMockSession(1, server)
	// matchCount 0 (u16 form) leaves the offset at -1: rejected.
	diff := append([]byte{0, 0, 0, 1}, make([]byte, 12)...)
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 4, SaveType: 1, RawDataPayload: diff})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("ack = %+v", ack)
	}
	if len(repo.atomic) != 0 {
		t.Error("diff error must not save")
	}
}

func TestCovC_Savedata_HouseTierCorruptionRestored(t *testing.T) {
	ptr := getPointers(cfg.ZZ)[pHouseTier]
	stored := covCSaveBlob("Hunter", func(d []byte) { d[ptr] = 0x02 })
	server, repo := covCSaveServer(t, stored, false)
	server.erupeConfig.SaveDumps.Enabled = true
	server.erupeConfig.SaveDumps.RawEnabled = true
	server.erupeConfig.SaveDumps.OutputDir = t.TempDir()
	s := createMockSession(1, server)
	s.Name = "Hunter"

	incoming := covCSaveBlob("Hunter", func(d []byte) {
		for i := 0; i < saveFieldHouseTier; i++ {
			d[ptr+i] = 0xFF
		}
	})
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 5, RawDataPayload: covCCompress(t, incoming)})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Fatalf("ack = %+v", ack)
	}
	if len(repo.atomic) != 1 {
		t.Fatalf("atomic saves = %d", len(repo.atomic))
	}
	if tier := repo.atomic[0].HouseTier; len(tier) == 0 || tier[0] != 0x02 {
		t.Errorf("house tier = %x, want restored 02...", tier)
	}
	for _, f := range []string{"1_savedata.bin", "1_raw-savedata.bin"} {
		if _, err := os.Stat(filepath.Join(server.erupeConfig.SaveDumps.OutputDir, "1", f)); err != nil {
			t.Errorf("dump %s missing: %v", f, err)
		}
	}
}

func TestCovC_Savedata_NewCharacterAdoptsName(t *testing.T) {
	server, repo := covCSaveServer(t, covCSaveBlob("", nil), true)
	s := createMockSession(1, server)
	s.Name = ""
	handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 6, RawDataPayload: covCCompress(t, covCSaveBlob("Fresh", nil))})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Fatalf("ack = %+v", ack)
	}
	if s.Name != "Fresh" || repo.savedName != "Fresh" {
		t.Errorf("session name %q, saved %q", s.Name, repo.savedName)
	}
}

func TestCovC_Savedata_SaveFailures(t *testing.T) {
	t.Run("atomic save fails", func(t *testing.T) {
		server, repo := covCSaveServer(t, covCSaveBlob("Hunter", nil), false)
		repo.atomicErr = errNotFound
		s := createMockSession(1, server)
		s.Name = "Hunter"
		handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 7, RawDataPayload: covCCompress(t, covCSaveBlob("Hunter", nil))})
		if ack := readAck(t, s); ack.ErrorCode != 1 {
			t.Errorf("ack = %+v", ack)
		}
	})
	t.Run("name update fails but save succeeds", func(t *testing.T) {
		server, repo := covCSaveServer(t, covCSaveBlob("Hunter", nil), false)
		repo.nameErr = errNotFound
		s := createMockSession(1, server)
		s.Name = "Hunter"
		handleMsgMhfSavedata(s, &mhfpacket.MsgMhfSavedata{AckHandle: 8, RawDataPayload: covCCompress(t, covCSaveBlob("Hunter", nil))})
		if ack := readAck(t, s); ack.ErrorCode != 0 {
			t.Errorf("ack = %+v", ack)
		}
		if len(repo.atomic) != 1 {
			t.Errorf("atomic saves = %d", len(repo.atomic))
		}
	})
}

func TestCovC_DumpSaveData_Errors(t *testing.T) {
	server := createMockServer()
	server.erupeConfig.SaveDumps.Enabled = true
	s := createMockSession(7, server)

	// OutputDir is a regular file: stat of the char dir fails with ENOTDIR.
	file := filepath.Join(t.TempDir(), "plainfile")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	server.erupeConfig.SaveDumps.OutputDir = file
	dumpSaveData(s, []byte{1}, "a")
	if _, err := os.Stat(filepath.Join(file, "7")); err == nil {
		t.Error("dir should not exist under a file")
	}

	// Target path is a directory: the write itself fails.
	out := t.TempDir()
	if err := os.MkdirAll(filepath.Join(out, "7", "7_b.bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	server.erupeConfig.SaveDumps.OutputDir = out
	dumpSaveData(s, []byte{1}, "b")
	if fi, err := os.Stat(filepath.Join(out, "7", "7_b.bin")); err != nil || !fi.IsDir() {
		t.Error("directory should be left untouched")
	}

	// MkdirAll fails: the parent is read-only.
	ro := t.TempDir()
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(ro, 0o700) }()
	server.erupeConfig.SaveDumps.OutputDir = filepath.Join(ro, "sub")
	dumpSaveData(s, []byte{1}, "c")
	if os.Geteuid() != 0 {
		if _, err := os.Stat(filepath.Join(ro, "sub")); err == nil {
			t.Error("dir should not have been created in read-only parent")
		}
	}
}

func TestCovC_Loaddata_Override(t *testing.T) {
	server := createMockServer()
	dir := t.TempDir()
	server.erupeConfig.BinPath = dir
	want := []byte("override-save")
	if err := os.WriteFile(filepath.Join(dir, "save_override.bin"), want, 0o644); err != nil {
		t.Fatal(err)
	}
	server.charRepo = newMockCharacterRepo()
	s := createMockSession(1, server)
	handleMsgMhfLoaddata(s, &mhfpacket.MsgMhfLoaddata{AckHandle: 1})
	if ack := readAck(t, s); !bytes.Equal(ack.Payload, want) {
		t.Errorf("payload = %q", ack.Payload)
	}
}

func TestCovC_Loaddata_OverrideUnreadableFallsBack(t *testing.T) {
	server := createMockServer()
	dir := t.TempDir()
	server.erupeConfig.BinPath = dir
	// A directory named save_override.bin stats fine but cannot be read.
	if err := os.Mkdir(filepath.Join(dir, "save_override.bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo := newMockCharacterRepo()
	server.charRepo = repo
	server.userBinary = NewUserBinaryStore()
	conn := &mockConn{}
	s := createMockSession(1, server)
	s.rawConn = conn
	handleMsgMhfLoaddata(s, &mhfpacket.MsgMhfLoaddata{AckHandle: 1})
	if !conn.WasClosed() {
		t.Error("missing savedata should close the connection")
	}
	if len(s.sendPackets) != 0 {
		t.Error("no ack expected when the connection is dropped")
	}
}

func TestCovC_Loaddata_DecompressError(t *testing.T) {
	server := createMockServer()
	server.erupeConfig.BinPath = t.TempDir()
	repo := newMockCharacterRepo()
	// Uncompressed data larger than the decompression limit.
	repo.columns["savedata"] = make([]byte, saveDataMaxDecompressedPayload+1)
	server.charRepo = repo
	server.userBinary = NewUserBinaryStore()
	s := createMockSession(1, server)
	s.Name = "Before"
	handleMsgMhfLoaddata(s, &mhfpacket.MsgMhfLoaddata{AckHandle: 1})
	ack := readAck(t, s)
	if ack.PayloadSize != uint(saveDataMaxDecompressedPayload+1) {
		t.Errorf("payload size = %d", ack.PayloadSize)
	}
	if s.Name != "" {
		t.Errorf("name = %q, want empty after failed decompress", s.Name)
	}
}
