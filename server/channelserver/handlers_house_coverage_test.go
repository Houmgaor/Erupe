package channelserver

import (
	"bytes"
	"testing"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/mhfitem"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// covCHouseRepo is a configurable HouseRepo built on the shared items mock.
type covCHouseRepo struct {
	*mockHouseRepoForItems
	err error // returned by every overridden read/write when set

	houses      map[uint32]HouseData
	searchRes   []HouseData
	searchErr   error
	state       uint8
	password    string
	contents    [7][]byte
	contentsErr error
	equip       map[uint8][]byte
	equipSet    map[uint8][]byte
	equipSetErr error
	titlesErr   error
	itemErr     error
}

func covCNewHouseRepo() *covCHouseRepo {
	return &covCHouseRepo{
		mockHouseRepoForItems: newMockHouseRepoForItems(),
		houses:                map[uint32]HouseData{},
		equip:                 map[uint8][]byte{},
		equipSet:              map[uint8][]byte{},
	}
}

func (m *covCHouseRepo) UpdateInterior(_ uint32, _ []byte) error            { return m.err }
func (m *covCHouseRepo) UpdateHouseState(_ uint32, _ uint8, _ string) error { return m.err }
func (m *covCHouseRepo) UpdateMission(_ uint32, _ []byte) error             { return m.err }
func (m *covCHouseRepo) GetMission(_ uint32) ([]byte, error)                { return nil, m.err }
func (m *covCHouseRepo) AcquireTitle(_ uint16, _ uint32) error              { return m.err }
func (m *covCHouseRepo) InitializeWarehouse(_ uint32) error                 { return m.err }
func (m *covCHouseRepo) RenameWarehouseBox(_ uint32, _, _ uint8, _ string) error {
	return m.err
}
func (m *covCHouseRepo) GetWarehouseNames(_ uint32) ([10]string, [10]string, error) {
	return [10]string{"Items"}, [10]string{1: "Gear"}, m.err
}
func (m *covCHouseRepo) GetTitles(_ uint32) ([]Title, error) { return nil, m.titlesErr }
func (m *covCHouseRepo) GetHouseByCharID(id uint32) (HouseData, error) {
	h, ok := m.houses[id]
	if !ok {
		return HouseData{}, errNotFound
	}
	return h, nil
}
func (m *covCHouseRepo) SearchHousesByName(_ string) ([]HouseData, error) {
	return m.searchRes, m.searchErr
}
func (m *covCHouseRepo) GetHouseAccess(_ uint32) (uint8, string, error) {
	return m.state, m.password, m.err
}
func (m *covCHouseRepo) GetHouseContents(_ uint32) ([]byte, []byte, []byte, []byte, []byte, []byte, []byte, error) {
	c := m.contents
	return c[0], c[1], c[2], c[3], c[4], c[5], c[6], m.contentsErr
}
func (m *covCHouseRepo) GetWarehouseItemData(id uint32, index uint8) ([]byte, error) {
	if m.itemErr != nil {
		return nil, m.itemErr
	}
	return m.mockHouseRepoForItems.GetWarehouseItemData(id, index)
}
func (m *covCHouseRepo) GetWarehouseEquipData(_ uint32, index uint8) ([]byte, error) {
	return m.equip[index], m.err
}
func (m *covCHouseRepo) SetWarehouseEquipData(_ uint32, index uint8, data []byte) error {
	m.equipSet[index] = data
	return m.equipSetErr
}

func covCHouseServer() (*Server, *covCHouseRepo) {
	server := createMockServer()
	server.erupeConfig.RealClientMode = cfg.ZZ
	repo := covCNewHouseRepo()
	server.houseRepo = repo
	server.charRepo = newMockCharacterRepo()
	server.guildRepo = &mockGuildRepo{}
	server.goocooRepo = newMockGoocooRepo()
	return server, repo
}

func TestCovC_UpdateInterior_RepoErrors(t *testing.T) {
	server, repo := covCHouseServer()
	s := createMockSession(1, server)
	rec := make([]byte, interiorRecordSize)

	repo.contentsErr = errNotFound
	handleMsgMhfUpdateInterior(s, &mhfpacket.MsgMhfUpdateInterior{AckHandle: 1, InteriorData: rec})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Errorf("read error ack = %+v", ack)
	}

	repo.contentsErr = nil
	repo.err = errNotFound
	handleMsgMhfUpdateInterior(s, &mhfpacket.MsgMhfUpdateInterior{AckHandle: 2, InteriorData: rec})
	if ack := readAck(t, s); ack.ErrorCode != 0 || ack.AckHandle != 2 {
		t.Errorf("write error ack = %+v", ack)
	}
}

func covCHouseCount(t *testing.T, s *Session) (uint16, *byteframe.ByteFrame) {
	t.Helper()
	bf := byteframe.NewByteFrameFromBytes(readAck(t, s).Payload)
	return bf.ReadUint16(), bf
}

func TestCovC_EnumerateHouse_Methods(t *testing.T) {
	server, repo := covCHouseServer()
	repo.houses[10] = HouseData{CharID: 10, HR: 5, GR: 6, Name: "Ten", HousePassword: "pw", HouseState: 2}
	repo.houses[11] = HouseData{CharID: 11, Name: "Eleven"}
	char := server.charRepo.(*mockCharacterRepo)
	char.strings["friends"] = "10,99"
	server.guildRepo = &mockGuildRepo{guild: &Guild{ID: 1}, members: []*GuildMember{{CharID: 11}, {CharID: 98}}}
	s := createMockSession(1, server)

	// Friends: only the existing house is listed.
	handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 1, Method: 1})
	n, bf := covCHouseCount(t, s)
	if n != 1 || bf.ReadUint32() != 10 || bf.ReadUint8() != 2 || bf.ReadUint8() != 3 || bf.ReadUint16() != 5 || bf.ReadUint16() != 6 {
		t.Errorf("friends listing wrong (n=%d)", n)
	}

	// Guild members.
	handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 2, Method: 2})
	if n, bf = covCHouseCount(t, s); n != 1 || bf.ReadUint32() != 11 {
		t.Errorf("guild listing n=%d", n)
	}

	// Name search, success then error.
	repo.searchRes = []HouseData{{CharID: 12}, {CharID: 13}}
	handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 3, Method: 3, Name: "x"})
	if n, _ = covCHouseCount(t, s); n != 2 {
		t.Errorf("search n=%d", n)
	}
	repo.searchErr = errNotFound
	handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 4, Method: 3})
	if n, _ = covCHouseCount(t, s); n != 0 {
		t.Errorf("search error n=%d", n)
	}

	// By char ID, found and missing; recent visitors is always empty.
	for _, tc := range []struct {
		method uint8
		cid    uint32
		want   uint16
	}{{4, 11, 1}, {4, 77, 0}, {5, 0, 0}} {
		handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 5, Method: tc.method, CharID: tc.cid})
		if n, _ = covCHouseCount(t, s); n != tc.want {
			t.Errorf("method %d cid %d: n=%d want %d", tc.method, tc.cid, n, tc.want)
		}
	}

	// Pre-G10 clients get no GR field.
	server.erupeConfig.RealClientMode = cfg.G9
	handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 6, Method: 4, CharID: 10})
	_, bf = covCHouseCount(t, s)
	bf.ReadUint32()
	bf.ReadUint8()
	bf.ReadUint8()
	bf.ReadUint16()
	if l := bf.ReadUint8(); l != 4 { // "Ten" + NUL straight after HR
		t.Errorf("name length = %d, want 4", l)
	}
}

func TestCovC_EnumerateHouse_GuildFailures(t *testing.T) {
	server, _ := covCHouseServer()
	server.charRepo = &covCCharReadErr{newMockCharacterRepo()}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 1, Method: 1})
	if n, _ := covCHouseCount(t, s); n != 0 {
		t.Errorf("friends error n=%d", n)
	}
	for _, g := range []*mockGuildRepo{{getErr: errNotFound}, {}, {guild: &Guild{ID: 1}, getMembersErr: errNotFound}} {
		server.guildRepo = g
		handleMsgMhfEnumerateHouse(s, &mhfpacket.MsgMhfEnumerateHouse{AckHandle: 2, Method: 2})
		if n, _ := covCHouseCount(t, s); n != 0 {
			t.Errorf("guild failure n=%d", n)
		}
	}
}

// covCCharReadErr fails string reads (friends list).
type covCCharReadErr struct{ *mockCharacterRepo }

func (m *covCCharReadErr) ReadString(_ uint32, _ string) (string, error) { return "", errNotFound }

func TestCovC_LoadHouse_Access(t *testing.T) {
	cases := []struct {
		name     string
		state    uint8
		password string
		pkt      mhfpacket.MsgMhfLoadHouse
		friends  string
		guild    *mockGuildRepo
		wantFail bool
	}{
		{"wrong password", 2, "pw", mhfpacket.MsgMhfLoadHouse{Destination: 4, CheckPass: true, Password: "no"}, "", &mockGuildRepo{}, true},
		{"friends only, stranger", 3, "", mhfpacket.MsgMhfLoadHouse{Destination: 4}, "5,6", &mockGuildRepo{}, true},
		{"friends only, friend", 3, "", mhfpacket.MsgMhfLoadHouse{Destination: 4}, "5,1", &mockGuildRepo{}, false},
		{"guild only, same guild", 4, "", mhfpacket.MsgMhfLoadHouse{Destination: 4}, "", &mockGuildRepo{guild: &Guild{ID: 3}}, false},
		{"guild only, applicant", 4, "", mhfpacket.MsgMhfLoadHouse{Destination: 4}, "", &mockGuildRepo{guild: &Guild{ID: 3}, hasAppResult: true, hasAppErr: errNotFound}, true},
		{"guild only, no guild", 4, "", mhfpacket.MsgMhfLoadHouse{Destination: 4}, "", &mockGuildRepo{getErr: errNotFound}, true},
		{"friends+guild, friend", 5, "", mhfpacket.MsgMhfLoadHouse{Destination: 4}, "1", &mockGuildRepo{getErr: errNotFound}, false},
		{"own house ignores state", 4, "pw", mhfpacket.MsgMhfLoadHouse{Destination: 9, CheckPass: true, Password: "no"}, "", &mockGuildRepo{getErr: errNotFound}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, repo := covCHouseServer()
			repo.state, repo.password = tc.state, tc.password
			repo.contents[3] = []byte{0xBB}
			server.charRepo.(*mockCharacterRepo).strings["friends"] = tc.friends
			server.guildRepo = tc.guild
			s := createMockSession(1, server)
			pkt := tc.pkt
			pkt.AckHandle, pkt.CharID = 1, 2
			handleMsgMhfLoadHouse(s, &pkt)
			ack := readAck(t, s)
			if (ack.ErrorCode == 1) != tc.wantFail {
				t.Errorf("error code = %d, wantFail %v", ack.ErrorCode, tc.wantFail)
			}
		})
	}
}

func TestCovC_LoadHouse_Destinations(t *testing.T) {
	server, repo := covCHouseServer()
	repo.err = errNotFound // access read fails: treated as open house
	repo.contents = [7][]byte{{1}, {2, 2}, nil, {4}, {5}, {8}, {10, 10}}
	goo := server.goocooRepo.(*mockGoocooRepo)
	goo.slots[0] = []byte{0xC0}
	goo.slots[2] = []byte{0xC2}
	s := createMockSession(1, server)

	others := append(append([]byte{1, 2, 2}, make([]byte, 19)...), defaultHouseInterior()...)
	cases := []struct {
		dest uint8
		want []byte
	}{
		{3, others},
		{4, []byte{4}},
		{5, []byte{5}},
		{8, []byte{8}},
		{9, defaultHouseInterior()},
		{10, []byte{10, 10, 0, 2, 0, 0, 0xC0, 0xC2}},
	}
	for _, tc := range cases {
		handleMsgMhfLoadHouse(s, &mhfpacket.MsgMhfLoadHouse{AckHandle: 1, CharID: 2, Destination: tc.dest})
		if ack := readAck(t, s); !bytes.Equal(ack.Payload, tc.want) {
			t.Errorf("dest %d payload = %x, want %x", tc.dest, ack.Payload, tc.want)
		}
	}

	// Unknown destination yields nothing, which is a failure.
	handleMsgMhfLoadHouse(s, &mhfpacket.MsgMhfLoadHouse{AckHandle: 1, CharID: 2, Destination: 7})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("empty response ack = %+v", ack)
	}

	repo.contentsErr = errNotFound
	handleMsgMhfLoadHouse(s, &mhfpacket.MsgMhfLoadHouse{AckHandle: 1, CharID: 2, Destination: 4})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("contents error ack = %+v", ack)
	}
}

func TestCovC_HouseMisc_RepoErrors(t *testing.T) {
	server, repo := covCHouseServer()
	repo.err = errNotFound
	repo.titlesErr = errNotFound
	s := createMockSession(1, server)

	handleMsgMhfUpdateHouse(s, &mhfpacket.MsgMhfUpdateHouse{AckHandle: 1, State: 2})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Errorf("update house ack = %+v", ack)
	}
	handleMsgMhfGetMyhouseInfo(s, &mhfpacket.MsgMhfGetMyhouseInfo{AckHandle: 2})
	if ack := readAck(t, s); !bytes.Equal(ack.Payload, make([]byte, 9)) {
		t.Errorf("myhouse default = %x", ack.Payload)
	}
	handleMsgMhfUpdateMyhouseInfo(s, &mhfpacket.MsgMhfUpdateMyhouseInfo{AckHandle: 3, Data: []byte{1}})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Errorf("update myhouse ack = %+v", ack)
	}
	handleMsgMhfEnumerateTitle(s, &mhfpacket.MsgMhfEnumerateTitle{AckHandle: 4})
	if ack := readAck(t, s); !bytes.Equal(ack.Payload, []byte{0, 0, 0, 0}) {
		t.Errorf("titles = %x", ack.Payload)
	}
	handleMsgMhfAcquireTitle(s, &mhfpacket.MsgMhfAcquireTitle{AckHandle: 5, TitleIDs: []uint16{1, 2}})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Errorf("acquire title ack = %+v", ack)
	}
}

func TestCovC_SaveDecoMyset_OldClientAndLoadError(t *testing.T) {
	server, _ := covCHouseServer()
	server.erupeConfig.RealClientMode = cfg.G9
	char := server.charRepo.(*mockCharacterRepo)
	s := createMockSession(1, server)

	// One 68-byte set at index 7 on a pre-G10 client.
	payload := byteframe.NewByteFrame()
	payload.WriteUint8(0)
	payload.WriteUint8(1)
	payload.WriteUint16(7)
	payload.WriteBytes(bytes.Repeat([]byte{0xAB}, 68))
	handleMsgMhfSaveDecoMyset(s, &mhfpacket.MsgMhfSaveDecoMyset{AckHandle: 1, RawDataPayload: payload.Data()})
	readAck(t, s)
	saved := char.columns["decomyset"]
	if len(saved) != 2+2+68 || saved[0] != 0 || saved[1] != 1 {
		t.Errorf("saved = %d bytes, header %x", len(saved), saved[:2])
	}

	char.loadColumnErr = errNotFound
	char.columns["decomyset"] = nil
	handleMsgMhfSaveDecoMyset(s, &mhfpacket.MsgMhfSaveDecoMyset{AckHandle: 2, RawDataPayload: payload.Data()})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Errorf("ack = %+v", ack)
	}
	if char.columns["decomyset"] != nil {
		t.Error("load error must not save")
	}
}

func TestCovC_OperateWarehouse(t *testing.T) {
	server, repo := covCHouseServer()
	s := createMockSession(1, server)

	handleMsgMhfOperateWarehouse(s, &mhfpacket.MsgMhfOperateWarehouse{AckHandle: 1, Operation: 0})
	bf := byteframe.NewByteFrameFromBytes(readAck(t, s).Payload)
	bf.ReadUint8()
	bf.ReadUint32()
	bf.ReadUint16()
	if n := bf.ReadUint8(); n != 2 {
		t.Errorf("named boxes = %d, want 2", n)
	}
	if typ, idx := bf.ReadUint8(), bf.ReadUint8(); typ != 0 || idx != 0 {
		t.Errorf("first box = %d/%d", typ, idx)
	}

	// Rename with a failing repo, rename out of range, and the init error path.
	repo.err = errNotFound
	handleMsgMhfOperateWarehouse(s, &mhfpacket.MsgMhfOperateWarehouse{AckHandle: 2, Operation: 2, BoxIndex: 3, Name: "x"})
	if ack := readAck(t, s); !bytes.Equal(ack.Payload, []byte{2}) {
		t.Errorf("rename payload = %x", ack.Payload)
	}
	handleMsgMhfOperateWarehouse(s, &mhfpacket.MsgMhfOperateWarehouse{AckHandle: 3, Operation: 2, BoxIndex: 10})
	if ack := readAck(t, s); !bytes.Equal(ack.Payload, []byte{2}) {
		t.Errorf("rename oob payload = %x", ack.Payload)
	}
	handleMsgMhfOperateWarehouse(s, &mhfpacket.MsgMhfOperateWarehouse{AckHandle: 4, Operation: 0})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Errorf("names error ack = %+v", ack)
	}
}

func TestCovC_WarehouseEquipment_ReadAndUpdate(t *testing.T) {
	server, repo := covCHouseServer()
	s := createMockSession(1, server)
	mode := server.erupeConfig.RealClientMode
	repo.equip[2] = mhfitem.SerializeWarehouseEquipment(createTestEquipment([]uint16{100, 200}, []uint32{1, 2}), mode)

	handleMsgMhfEnumerateWarehouse(s, &mhfpacket.MsgMhfEnumerateWarehouse{AckHandle: 1, BoxType: 1, BoxIndex: 2})
	if ack := readAck(t, s); !bytes.Equal(ack.Payload, repo.equip[2]) {
		t.Error("enumerate should round-trip the stored equipment")
	}
	if got := warehouseGetEquipment(s, 11); len(got) != 0 {
		t.Errorf("index 11 returned %d items", len(got))
	}

	// Update: change #1 to 150, remove #2 (item 0), add a new piece.
	updates := createTestEquipment([]uint16{150, 0, 300}, []uint32{1, 2, 0})
	handleMsgMhfUpdateWarehouse(s, &mhfpacket.MsgMhfUpdateWarehouse{AckHandle: 2, BoxType: 1, BoxIndex: 2, UpdatedEquipment: updates})
	if ack := readAck(t, s); ack.ErrorCode != 0 {
		t.Fatalf("update ack = %+v", ack)
	}
	bf := byteframe.NewByteFrameFromBytes(repo.equipSet[2])
	n := bf.ReadUint16()
	bf.ReadUint16()
	ids := map[uint16]bool{}
	for i := 0; i < int(n); i++ {
		ids[mhfitem.ReadWarehouseEquipment(bf, mode).ItemID] = true
	}
	if n != 2 || !ids[150] || !ids[300] {
		t.Errorf("saved %d pieces: %v", n, ids)
	}

	repo.equipSetErr = errNotFound
	handleMsgMhfUpdateWarehouse(s, &mhfpacket.MsgMhfUpdateWarehouse{AckHandle: 3, BoxType: 1, BoxIndex: 2})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("equip save error ack = %+v", ack)
	}
}

func TestCovC_Warehouse_ReadErrors(t *testing.T) {
	server, repo := covCHouseServer()
	s := createMockSession(1, server)
	repo.err = errNotFound
	repo.itemErr = errNotFound
	if got := warehouseGetEquipment(s, 1); len(got) != 0 {
		t.Errorf("equipment on error = %d", len(got))
	}
	if got := warehouseGetItems(s, 1); len(got) != 0 {
		t.Errorf("items on error = %d", len(got))
	}
	if got := warehouseGetItems(s, 11); len(got) != 0 {
		t.Errorf("items index 11 = %d", len(got))
	}

	// Item save error fails the update.
	repo.setErr = errNotFound
	handleMsgMhfUpdateWarehouse(s, &mhfpacket.MsgMhfUpdateWarehouse{AckHandle: 1, BoxType: 0, BoxIndex: 1})
	if ack := readAck(t, s); ack.ErrorCode != 1 {
		t.Errorf("item save error ack = %+v", ack)
	}
	// A failing gift box write is logged only.
	addWarehouseItem(s, mhfitem.MHFItemStack{Item: mhfitem.MHFItem{ItemID: 5}, Quantity: 1})
	if len(repo.setData[10]) == 0 {
		t.Error("gift box write not attempted")
	}
}
