package channelserver

import (
	"encoding/binary"
	"testing"
	"time"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"

	"github.com/jmoiron/sqlx"
)

// covACampaignEnv is a DB-backed server/session pair for campaign tests.
type covACampaignEnv struct {
	db     *sqlx.DB
	server *Server
	s      *Session
	charID uint32
}

func covASetupCampaign(t *testing.T) *covACampaignEnv {
	t.Helper()
	db := SetupTestDB(t)
	server := createMockServer()
	server.erupeConfig.RealClientMode = cfg.ZZ
	SetTestDB(server, db)
	userID := CreateTestUser(t, db, "covA_campaign_user")
	charID := CreateTestCharacter(t, db, userID, "CovACamp")
	return &covACampaignEnv{db: db, server: server, s: createMockSession(charID, server), charID: charID}
}

func (e *covACampaignEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// covAInsertCampaign inserts a fully populated campaign row.
func (e *covACampaignEnv) insertCampaign(t *testing.T, id, stamps, rewardType int, end time.Time) {
	t.Helper()
	e.exec(t, `INSERT INTO campaigns (id, min_hr, max_hr, min_sr, max_sr, min_gr, max_gr, reward_type, stamps,
		receive_type, background_id, start_time, end_time, title, reward, link, code_prefix)
		VALUES ($1, 1, 999, 0, 999, 0, 999, $2, $3, 1, 7, $4, $5, 'Title', 'Reward', 'http://x', 'PFX')`,
		id, rewardType, stamps, end.Add(-72*time.Hour), end)
}

func TestCovA_EnumerateCampaign_DB(t *testing.T) {
	for _, mode := range []cfg.Mode{cfg.ZZ, cfg.G2} {
		env := covASetupCampaign(t)
		env.server.erupeConfig.RealClientMode = mode
		end := time.Now().Add(-time.Hour).Truncate(time.Second) // already ended
		env.insertCampaign(t, 10, 3, 1, end)
		env.exec(t, `INSERT INTO campaign_categories (id, type, title, description) VALUES (5, 2, 'Cat', 'Desc')`)
		env.exec(t, `INSERT INTO campaign_category_links (campaign_id, category_id) VALUES (10, 5)`)

		handleMsgMhfEnumerateCampaign(env.s, &mhfpacket.MsgMhfEnumerateCampaign{AckHandle: 1})
		ack := covAReadAck(t, env.s)
		if ack.errorCode != 0 {
			t.Fatalf("mode %d: err=%d", int(mode), ack.errorCode)
		}
		bf := byteframe.NewByteFrameFromBytes(ack.payload)
		if n := bf.ReadUint8(); n != 1 {
			t.Fatalf("event count = %d", n)
		}
		if id := bf.ReadUint32(); id != 10 {
			t.Errorf("event id = %d", id)
		}
		bf.ReadUint32()
		if minHR := bf.ReadInt16(); minHR != 1 {
			t.Errorf("minHR = %d", minHR)
		}
		bf.ReadInt16()
		bf.ReadInt16()
		bf.ReadInt16()
		if mode >= cfg.G3 {
			bf.ReadInt16()
			bf.ReadInt16()
		}
		if rt := bf.ReadUint16(); rt != 1 {
			t.Errorf("reward type = %d", rt)
		}
		if st := bf.ReadUint8(); st != 3 {
			t.Errorf("stamps = %d", st)
		}
		bf.ReadUint8()
		if bg := bf.ReadUint16(); bg != 7 {
			t.Errorf("background = %d", bg)
		}
		bf.ReadUint16()
		bf.ReadUint32()
		if e := bf.ReadUint32(); e != uint32(end.Unix()) {
			t.Errorf("end = %d, want %d", e, end.Unix())
		}
		if !bf.ReadBool() {
			t.Error("ended flag should be true")
		}
		for _, want := range []string{"Title", "Reward", "PFX", "", "http://x"} {
			l := bf.ReadUint8()
			got := string(bf.ReadBytes(uint(l))[:l-1])
			if got != want {
				t.Errorf("string = %q, want %q", got, want)
			}
		}
		if n := bf.ReadUint8(); n != 1 {
			t.Fatalf("category count = %d", n)
		}
		if id := bf.ReadUint16(); id != 5 {
			t.Errorf("category id = %d", id)
		}
		if ty := bf.ReadUint8(); ty != 2 {
			t.Errorf("category type = %d", ty)
		}
		tl, dl := bf.ReadUint8(), bf.ReadUint8()
		if string(bf.ReadBytes(uint(tl))) != "Cat" || string(bf.ReadBytes(uint(dl))) != "Desc" {
			t.Error("category title/description mismatch")
		}
		if n := bf.ReadUint8(); n != 1 {
			t.Fatalf("link count = %d", n)
		}
		if cat, camp := bf.ReadUint16(), bf.ReadUint32(); cat != 5 || camp != 10 {
			t.Errorf("link = %d/%d", cat, camp)
		}
		if bf.Err() != nil {
			t.Fatal(bf.Err())
		}
	}
}

func TestCovA_EnumerateCampaign_ManyRows(t *testing.T) {
	env := covASetupCampaign(t)
	env.exec(t, `INSERT INTO campaigns (id, min_hr, max_hr, min_sr, max_sr, min_gr, max_gr, reward_type, stamps,
		receive_type, background_id, start_time, end_time, title, reward, link, code_prefix)
		SELECT g, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, now(), now(), '', '', '', '' FROM generate_series(1, 300) g`)
	env.exec(t, `INSERT INTO campaign_categories (id, type, title, description) SELECT g, 0, '', '' FROM generate_series(1, 260) g`)
	env.exec(t, `INSERT INTO campaign_category_links (campaign_id, category_id) SELECT g, g FROM generate_series(1, 256) g`)

	handleMsgMhfEnumerateCampaign(env.s, &mhfpacket.MsgMhfEnumerateCampaign{AckHandle: 1})
	ack := covAReadAck(t, env.s)
	if ack.errorCode != 0 {
		t.Fatalf("err=%d", ack.errorCode)
	}
	if ack.payload[0] != 255 || binary.BigEndian.Uint16(ack.payload[1:3]) != 300 {
		t.Errorf("extended event count header = % x", ack.payload[:3])
	}
}

func TestCovA_StateCampaign_DB(t *testing.T) {
	env := covASetupCampaign(t)
	env.insertCampaign(t, 20, 2, 1, time.Now().Add(24*time.Hour))
	env.insertCampaign(t, 21, 0, 1, time.Now().Add(-24*time.Hour))

	state := func(id uint32) (uint16, uint16, []uint32) {
		handleMsgMhfStateCampaign(env.s, &mhfpacket.MsgMhfStateCampaign{AckHandle: 1, CampaignID: id})
		ack := covAReadAck(t, env.s)
		if ack.errorCode != 0 {
			t.Fatalf("campaign %d: err=%d", id, ack.errorCode)
		}
		bf := byteframe.NewByteFrameFromBytes(ack.payload)
		n, st := bf.ReadUint16(), bf.ReadUint16()
		var ids []uint32
		for i := 0; i < int(n); i++ {
			ids = append(ids, bf.ReadUint32())
		}
		return n, st, ids
	}

	if n, st, _ := state(20); n != 0 || st != 0 {
		t.Errorf("no stamps: n=%d state=%d", n, st)
	}
	env.exec(t, `INSERT INTO campaign_state (campaign_id, character_id, code) VALUES (20, $1, 'a'), (20, $1, 'b')`, env.charID)
	if n, st, ids := state(20); n != 2 || st != 2 || len(ids) != 2 {
		t.Errorf("complete: n=%d state=%d ids=%v", n, st, ids)
	}
	env.exec(t, `INSERT INTO campaign_state (campaign_id, character_id, code) VALUES (21, $1, 'c')`, env.charID)
	if n, st, _ := state(21); n != 1 || st != 0 {
		t.Errorf("expired: n=%d state=%d", n, st)
	}

	// Unknown campaign → QueryRow fails → fail ack.
	handleMsgMhfStateCampaign(env.s, &mhfpacket.MsgMhfStateCampaign{AckHandle: 1, CampaignID: 999})
	if ack := covAReadAck(t, env.s); ack.errorCode != 1 {
		t.Errorf("unknown campaign: err=%d, want 1", ack.errorCode)
	}
}

func TestCovA_ApplyCampaign_DB(t *testing.T) {
	env := covASetupCampaign(t)
	env.insertCampaign(t, 30, 1, 1, time.Now().Add(24*time.Hour))
	env.exec(t, `INSERT INTO campaign_codes (code, campaign_id, multi) VALUES ('SINGLE', 30, false), ('MULTI', 30, true)`)
	other := CreateTestCharacter(t, env.db, CreateTestUser(t, env.db, "covA_campaign_other"), "CovAOther")
	otherS := createMockSession(other, env.server)

	apply := func(s *Session, code string, campaign uint32) uint8 {
		handleMsgMhfApplyCampaign(s, &mhfpacket.MsgMhfApplyCampaign{AckHandle: 1, CampaignID: campaign, Code: code})
		ack := covAReadAck(t, s)
		if ack.isBuffer {
			t.Error("apply campaign should send a simple ack")
		}
		return ack.errorCode
	}

	if apply(env.s, "NOPE", 30) != 1 {
		t.Error("unknown code should fail")
	}
	if apply(env.s, "SINGLE", 31) != 1 {
		t.Error("code for another campaign should fail")
	}
	if apply(env.s, "SINGLE", 30) != 0 {
		t.Error("first single-use redemption should succeed")
	}
	if apply(otherS, "SINGLE", 30) != 1 {
		t.Error("single-use code must not be redeemable by another character")
	}
	if apply(env.s, "MULTI", 30) != 0 || apply(otherS, "MULTI", 30) != 0 {
		t.Error("multi code should be redeemable once per character")
	}
	if apply(env.s, "MULTI", 30) != 1 {
		t.Error("multi code reuse by the same character should fail")
	}
	var n int
	if err := env.db.Get(&n, `SELECT COUNT(*) FROM campaign_state WHERE campaign_id = 30`); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("campaign_state rows = %d, want 3", n)
	}
}

// covAEnumerateItems decodes an EnumerateItem payload.
func covAEnumerateItems(t *testing.T, env *covACampaignEnv, campaign uint32) []CampaignReward {
	t.Helper()
	handleMsgMhfEnumerateItem(env.s, &mhfpacket.MsgMhfEnumerateItem{AckHandle: 1, CampaignID: campaign})
	ack := covAReadAck(t, env.s)
	if ack.errorCode != 0 {
		t.Fatalf("campaign %d: err=%d", campaign, ack.errorCode)
	}
	bf := byteframe.NewByteFrameFromBytes(ack.payload)
	n := bf.ReadUint16()
	if n == 0 {
		if len(ack.payload) != 4 {
			t.Errorf("empty list payload len = %d, want 4", len(ack.payload))
		}
		return nil
	}
	var out []CampaignReward
	for i := 0; i < int(n); i++ {
		r := CampaignReward{ID: bf.ReadUint32(), ItemType: bf.ReadUint16(), Quantity: bf.ReadUint16(), ItemID: bf.ReadUint16()}
		bf.ReadUint16()
		bf.ReadUint32()
		r.Deadline = time.Unix(int64(bf.ReadUint32()), 0)
		out = append(out, r)
	}
	return out
}

func TestCovA_EnumerateItem_DB(t *testing.T) {
	env := covASetupCampaign(t)
	end := time.Now().Add(24 * time.Hour).Truncate(time.Second)
	env.insertCampaign(t, 40, 1, 1, end) // regular rewards
	env.insertCampaign(t, 41, 1, 2, end) // quest-unlock campaign
	env.insertCampaign(t, 42, 5, 1, end) // not enough stamps
	env.insertCampaign(t, 43, 1, 1, end) // no rewards
	env.exec(t, `INSERT INTO campaign_rewards (id, campaign_id, item_type, quantity, item_id) VALUES
		(400, 40, 7, 3, 1234), (401, 40, 7, 1, 1235),
		(410, 41, 9, 1, 23000), (411, 41, 7, 2, 555), (420, 42, 7, 1, 1)`)
	env.exec(t, `INSERT INTO campaign_state (campaign_id, character_id, code) VALUES (40, $1, 'a'), (41, $1, 'b'), (42, $1, 'c'), (43, $1, 'd')`, env.charID)

	items := covAEnumerateItems(t, env, 40)
	if len(items) != 2 || items[0].ItemID != 1234 || items[0].Quantity != 3 || items[0].ItemType != 7 {
		t.Errorf("regular rewards = %+v", items)
	}
	env.exec(t, `INSERT INTO campaign_rewards_claimed (reward_id, character_id) VALUES (400, $1)`, env.charID)
	if items = covAEnumerateItems(t, env, 40); len(items) != 1 || items[0].ID != 401 {
		t.Errorf("after claim = %+v, want only 401", items)
	}

	// Quest campaign before the quest was accepted: only item_type 9 with deadline.
	items = covAEnumerateItems(t, env, 41)
	if len(items) != 1 || items[0].ID != 410 || items[0].ItemID != 23000 || items[0].Deadline.Unix() != end.Unix() {
		t.Errorf("quest campaign (no quest) = %+v", items)
	}
	env.exec(t, `INSERT INTO campaign_quest (campaign_id, character_id) VALUES (41, $1)`, env.charID)
	items = covAEnumerateItems(t, env, 41)
	if len(items) != 1 || items[0].ID != 411 || items[0].Deadline.Unix() != 0 {
		t.Errorf("quest campaign (quest accepted) = %+v", items)
	}

	if items = covAEnumerateItems(t, env, 42); items != nil {
		t.Errorf("insufficient stamps should list nothing, got %+v", items)
	}
	if items = covAEnumerateItems(t, env, 43); items != nil {
		t.Errorf("campaign without rewards should list nothing, got %+v", items)
	}

	handleMsgMhfEnumerateItem(env.s, &mhfpacket.MsgMhfEnumerateItem{AckHandle: 1, CampaignID: 999})
	if ack := covAReadAck(t, env.s); ack.errorCode != 1 {
		t.Errorf("unknown campaign: err=%d, want 1", ack.errorCode)
	}
}

func TestCovA_AcquireAndTransferItem_DB(t *testing.T) {
	env := covASetupCampaign(t)
	env.insertCampaign(t, 50, 1, 2, time.Now().Add(time.Hour))
	env.exec(t, `INSERT INTO campaign_rewards (id, campaign_id, item_type, quantity, item_id) VALUES (500, 50, 9, 1, 23005), (501, 50, 7, 1, 1)`)
	env.exec(t, `INSERT INTO event_quests (id, max_players, quest_type, quest_id, mark, flags, active_days, inactive_days) VALUES (77, 4, 9, 23005, 0, 0, 0, 0)`)

	handleMsgMhfAcquireItem(env.s, &mhfpacket.MsgMhfAcquireItem{AckHandle: 1, RewardIDs: []uint32{500, 501}})
	if ack := covAReadAck(t, env.s); ack.errorCode != 0 {
		t.Fatalf("acquire err=%d", ack.errorCode)
	}
	var claimed int
	_ = env.db.Get(&claimed, `SELECT COUNT(*) FROM campaign_rewards_claimed WHERE character_id = $1`, env.charID)
	if claimed != 2 {
		t.Errorf("claimed rows = %d, want 2", claimed)
	}
	handleMsgMhfAcquireItem(env.s, &mhfpacket.MsgMhfAcquireItem{AckHandle: 1, RewardIDs: []uint32{99999}})
	if ack := covAReadAck(t, env.s); ack.errorCode != 1 {
		t.Errorf("acquire unknown reward: err=%d, want 1", ack.errorCode)
	}

	// Non-campaign transfer: no row, success.
	handleMsgMhfTransferItem(env.s, &mhfpacket.MsgMhfTransferItem{AckHandle: 1, QuestID: 77, ItemType: 7})
	if ack := covAReadAck(t, env.s); ack.errorCode != 0 {
		t.Errorf("transfer type 7: err=%d", ack.errorCode)
	}
	// Unknown event quest: still success, no row.
	handleMsgMhfTransferItem(env.s, &mhfpacket.MsgMhfTransferItem{AckHandle: 1, QuestID: 12345, ItemType: 9})
	if ack := covAReadAck(t, env.s); ack.errorCode != 0 {
		t.Errorf("transfer unknown quest: err=%d", ack.errorCode)
	}
	handleMsgMhfTransferItem(env.s, &mhfpacket.MsgMhfTransferItem{AckHandle: 1, QuestID: 77, ItemType: 9})
	if ack := covAReadAck(t, env.s); ack.errorCode != 0 {
		t.Errorf("transfer quest ticket: err=%d", ack.errorCode)
	}
	var cq int
	_ = env.db.Get(&cq, `SELECT COUNT(*) FROM campaign_quest WHERE campaign_id = 50 AND character_id = $1`, env.charID)
	if cq != 1 {
		t.Errorf("campaign_quest rows = %d, want 1", cq)
	}

	// Insert failure (character row missing → FK violation) → fail ack.
	ghost := createMockSession(987654, env.server)
	handleMsgMhfTransferItem(ghost, &mhfpacket.MsgMhfTransferItem{AckHandle: 1, QuestID: 77, ItemType: 9})
	if ack := covAReadAck(t, ghost); ack.errorCode != 1 {
		t.Errorf("transfer with FK failure: err=%d, want 1", ack.errorCode)
	}
}

// TestCovA_Campaign_DBErrors drives every DB error branch with an
// unreachable database; each handler must still ACK (with failure).
func TestCovA_Campaign_DBErrors(t *testing.T) {
	server := createMockServer()
	server.db = covABrokenDB(t)
	s := createMockSession(1, server)

	cases := []struct {
		name    string
		run     func()
		wantErr uint8
	}{
		{"enumerate campaign", func() { handleMsgMhfEnumerateCampaign(s, &mhfpacket.MsgMhfEnumerateCampaign{AckHandle: 1}) }, 1},
		{"state campaign", func() { handleMsgMhfStateCampaign(s, &mhfpacket.MsgMhfStateCampaign{AckHandle: 1}) }, 1},
		{"apply campaign", func() { handleMsgMhfApplyCampaign(s, &mhfpacket.MsgMhfApplyCampaign{AckHandle: 1, Code: "X"}) }, 1},
		{"enumerate item", func() { handleMsgMhfEnumerateItem(s, &mhfpacket.MsgMhfEnumerateItem{AckHandle: 1}) }, 1},
		{"acquire item", func() { handleMsgMhfAcquireItem(s, &mhfpacket.MsgMhfAcquireItem{AckHandle: 1, RewardIDs: []uint32{1}}) }, 1},
		{"acquire nothing", func() { handleMsgMhfAcquireItem(s, &mhfpacket.MsgMhfAcquireItem{AckHandle: 1}) }, 0},
		// Lookup failure on transfer is tolerated (success ack).
		{"transfer item", func() {
			handleMsgMhfTransferItem(s, &mhfpacket.MsgMhfTransferItem{AckHandle: 1, ItemType: 9})
		}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.run()
			ack := covAReadAck(t, s)
			if ack.errorCode != tc.wantErr {
				t.Errorf("err=%d, want %d", ack.errorCode, tc.wantErr)
			}
			covANoMorePackets(t, s)
		})
	}
}

func TestCovA_TransferItem_NoDB(t *testing.T) {
	server := createMockServer()
	s := createMockSession(1, server)
	handleMsgMhfTransferItem(s, &mhfpacket.MsgMhfTransferItem{AckHandle: 4, ItemType: 9})
	ack := covAReadAck(t, s)
	if ack.errorCode != 0 || ack.ackHandle != 4 {
		t.Errorf("err=%d handle=%d", ack.errorCode, ack.ackHandle)
	}
	for _, n := range []int{-1, 0, 1, 5} {
		want := n
		if n < 1 {
			want = 1
		}
		if got := campaignRequiredStamps(n); got != want {
			t.Errorf("campaignRequiredStamps(%d) = %d, want %d", n, got, want)
		}
	}
}
