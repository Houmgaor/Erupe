package channelserver

import (
	"testing"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/mhfitem"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// covCStampResp is the decoded MsgMhfStampcardStamp response.
type covCStampResp struct {
	hr, gr, before, after, tier, unk, item, qty uint16
}

func covCReadStamp(t *testing.T, s *Session, withGR bool) covCStampResp {
	t.Helper()
	ack := readAck(t, s)
	if ack.ErrorCode != 0 {
		t.Fatalf("unexpected fail ack")
	}
	bf := byteframe.NewByteFrameFromBytes(ack.Payload)
	var r covCStampResp
	r.hr = bf.ReadUint16()
	if withGR {
		r.gr = bf.ReadUint16()
	}
	r.before = bf.ReadUint16()
	r.after = bf.ReadUint16()
	r.tier = bf.ReadUint16()
	r.unk = bf.ReadUint16()
	r.item = bf.ReadUint16()
	r.qty = bf.ReadUint16()
	return r
}

func covCStampServer(mode cfg.Mode, stamps int) (*Server, *mockCharacterRepo, *mockHouseRepoForItems) {
	server := createMockServer()
	server.erupeConfig.RealClientMode = mode
	charRepo := newMockCharacterRepo()
	charRepo.ints["stampcard"] = stamps
	server.charRepo = charRepo
	houseRepo := newMockHouseRepoForItems()
	server.houseRepo = houseRepo
	return server, charRepo, houseRepo
}

func covCGiftBox(t *testing.T, repo *mockHouseRepoForItems) []mhfitem.MHFItemStack {
	t.Helper()
	data := repo.setData[10]
	if len(data) == 0 {
		return nil
	}
	bf := byteframe.NewByteFrameFromBytes(data)
	n := bf.ReadUint16()
	bf.ReadUint16()
	var items []mhfitem.MHFItemStack
	for i := 0; i < int(n); i++ {
		items = append(items, mhfitem.ReadWarehouseItem(bf))
	}
	return items
}

func TestCovC_StampcardStamp_Tier2Reward(t *testing.T) {
	server, charRepo, houseRepo := covCStampServer(cfg.ZZ, 28)
	s := createMockSession(1, server)
	handleMsgMhfStampcardStamp(s, &mhfpacket.MsgMhfStampcardStamp{
		AckHandle: 1, HR: 7, GR: 9, Stamps: 3,
		Reward1: 11, Reward2: 22, Item1: 100, Quantity1: 1, Item2: 200, Quantity2: 4,
	})
	r := covCReadStamp(t, s, true)
	if r.hr != 7 || r.gr != 9 || r.before != 28 || r.after != 31 {
		t.Errorf("header = %+v", r)
	}
	if r.tier != 2 || r.unk != 22 || r.item != 200 || r.qty != 4 {
		t.Errorf("reward = %+v", r)
	}
	if charRepo.ints["stampcard"] != 31 {
		t.Errorf("stampcard = %d", charRepo.ints["stampcard"])
	}
	box := covCGiftBox(t, houseRepo)
	if len(box) != 1 || box[0].Item.ItemID != 200 || box[0].Quantity != 4 {
		t.Errorf("gift box = %+v", box)
	}
}

func TestCovC_StampcardStamp_Tier1Reward(t *testing.T) {
	server, _, houseRepo := covCStampServer(cfg.ZZ, 14)
	s := createMockSession(1, server)
	handleMsgMhfStampcardStamp(s, &mhfpacket.MsgMhfStampcardStamp{
		AckHandle: 1, Stamps: 1, Reward1: 11, Item1: 100, Quantity1: 2,
	})
	r := covCReadStamp(t, s, true)
	if r.tier != 1 || r.unk != 11 || r.item != 100 || r.qty != 2 {
		t.Errorf("reward = %+v", r)
	}
	if box := covCGiftBox(t, houseRepo); len(box) != 1 || box[0].Item.ItemID != 100 {
		t.Errorf("gift box = %+v", box)
	}
}

func TestCovC_StampcardStamp_NoReward(t *testing.T) {
	server, _, houseRepo := covCStampServer(cfg.ZZ, 1)
	s := createMockSession(1, server)
	handleMsgMhfStampcardStamp(s, &mhfpacket.MsgMhfStampcardStamp{AckHandle: 1, Stamps: 1})
	r := covCReadStamp(t, s, true)
	if r.tier != 0 || r.item != 0 || r.after != 2 {
		t.Errorf("resp = %+v", r)
	}
	if len(houseRepo.setData) != 0 {
		t.Error("no gift box write expected")
	}
}

func TestCovC_StampcardStamp_OldClientRewardTable(t *testing.T) {
	// F5 is <= Z1 (fixed reward table) and < G1 (no GR field).
	server, _, _ := covCStampServer(cfg.F5, 29)
	s := createMockSession(1, server)
	handleMsgMhfStampcardStamp(s, &mhfpacket.MsgMhfStampcardStamp{
		AckHandle: 1, HR: 120, Stamps: 1, Item2: 1, Quantity2: 1,
	})
	r := covCReadStamp(t, s, false)
	// HR 120 matches the {100, 6164, 3, 5392, 1} row: tier 2 gives Item2/Quantity2.
	if r.hr != 120 || r.tier != 2 || r.item != 5392 || r.qty != 1 {
		t.Errorf("resp = %+v", r)
	}
}

func TestCovC_StampcardStamp_AdjustError(t *testing.T) {
	server, charRepo, _ := covCStampServer(cfg.ZZ, 0)
	charRepo.adjustErr = errNotFound
	s := createMockSession(1, server)
	handleMsgMhfStampcardStamp(s, &mhfpacket.MsgMhfStampcardStamp{AckHandle: 5, Stamps: 1})
	ack := readAck(t, s)
	if ack.ErrorCode != 1 || ack.AckHandle != 5 {
		t.Errorf("ack = %+v", ack)
	}
}

// covCUserRepoItemsErr makes the union item box fail to load and save.
type covCUserRepoItemsErr struct{ *mockUserRepoForItems }

func (m *covCUserRepoItemsErr) GetItemBox(_ uint32) ([]byte, error) { return nil, errNotFound }
func (m *covCUserRepoItemsErr) SetItemBox(_ uint32, _ []byte) error { return errNotFound }

func TestCovC_UnionItem_RepoErrors(t *testing.T) {
	server := createMockServer()
	server.userRepo = &covCUserRepoItemsErr{&mockUserRepoForItems{}}
	s := createMockSession(1, server)
	handleMsgMhfUpdateUnionItem(s, &mhfpacket.MsgMhfUpdateUnionItem{AckHandle: 3})
	if ack := readAck(t, s); ack.ErrorCode != 0 || ack.AckHandle != 3 {
		t.Errorf("ack = %+v", ack)
	}
	handleMsgMhfEnumerateUnionItem(s, &mhfpacket.MsgMhfEnumerateUnionItem{AckHandle: 4})
	ack := readAck(t, s)
	if len(ack.Payload) < 2 || ack.Payload[0] != 0 || ack.Payload[1] != 0 {
		t.Errorf("payload = %x", ack.Payload)
	}
}
