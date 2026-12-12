package channelserver

import (
	"encoding/binary"
	"testing"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// covBOpsFixture builds a server with a leader membership, a guild 10 and a
// character repo able to produce fresh save data for handleDonateRP.
func covBOpsFixture() (*Server, *covBGuildRepo) {
	server, repo := covBServer(cfg.ZZ)
	repo.guild = &Guild{ID: 10, Name: "Ops", GuildLeader: GuildLeader{LeaderCharID: 1}}
	repo.membership = &GuildMember{GuildID: 10, CharID: 1, IsLeader: true, OrderIndex: 1}
	charMock := newMockCharacterRepo()
	charMock.loadSaveDataID = 1
	charMock.loadSaveDataData = covBSaveWithRP(100)
	charMock.loadSaveDataName = "Donor"
	server.charRepo = charMock
	server.mailRepo = &mockMailRepo{}
	ensureGuildService(server)
	return server, repo
}

// covBSaveWithRP builds a compressed ZZ save blob holding the given RP.
func covBSaveWithRP(rp uint16) []byte {
	save := &CharacterSaveData{
		Mode:       cfg.ZZ,
		Pointers:   getPointers(cfg.ZZ),
		decompSave: make([]byte, 150000),
		RP:         rp,
	}
	save.updateSaveDataWithStruct()
	if err := save.Compress(); err != nil {
		panic(err)
	}
	return save.compSave
}

func TestCovB_OperateGuild_MembershipError(t *testing.T) {
	server, repo := covBOpsFixture()
	repo.getMemberErr = errCovB
	s := createMockSession(1, server)
	handleMsgMhfOperateGuild(s, &mhfpacket.MsgMhfOperateGuild{AckHandle: 1, GuildID: 10, Action: mhfpacket.OperateGuildDisband})
	if ack := covBReadAck(t, s); ack.code != 1 {
		t.Errorf("code = %d, want 1", ack.code)
	}
	if repo.disbandedID != 0 {
		t.Error("disband must not run")
	}
}

func TestCovB_OperateGuild_SimpleActions(t *testing.T) {
	tests := []struct {
		name   string
		action mhfpacket.OperateGuildAction
		data1  *byteframe.ByteFrame
		data2  *byteframe.ByteFrame
		setup  func(r *covBGuildRepo)
		check  func(t *testing.T, r *covBGuildRepo, ack covBAckResult)
	}{
		{
			name: "deny applications", action: mhfpacket.OperateGuildSetApplicationDeny,
			setup: func(r *covBGuildRepo) { r.setRecruitingErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.recruitingSet == nil || *r.recruitingSet {
					t.Error("expected SetRecruiting(false)")
				}
			},
		},
		{
			name: "allow applications", action: mhfpacket.OperateGuildSetApplicationAllow,
			setup: func(r *covBGuildRepo) { r.setRecruitingErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.recruitingSet == nil || !*r.recruitingSet {
					t.Error("expected SetRecruiting(true)")
				}
			},
		},
		{
			name: "update comment save error", action: mhfpacket.OperateGuildUpdateComment,
			data2: covBStringBF("New comment"),
			setup: func(r *covBGuildRepo) { r.saveErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, ack covBAckResult) {
				if r.guild.Comment != "New comment" || ack.code != 0 {
					t.Errorf("comment=%q code=%d", r.guild.Comment, ack.code)
				}
			},
		},
		{
			name: "update motto save error", action: mhfpacket.OperateGuildUpdateMotto,
			data1: newMottoBF(4, 6),
			setup: func(r *covBGuildRepo) { r.saveErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.guild.SubMotto != 4 || r.guild.MainMotto != 6 {
					t.Errorf("motto = %d/%d", r.guild.MainMotto, r.guild.SubMotto)
				}
			},
		},
		{
			name: "rename pugi 1", action: mhfpacket.OperateGuildRenamePugi1, data2: covBStringBF("Poogie1"),
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.guild.PugiName1 != "Poogie1" {
					t.Errorf("name = %q", r.guild.PugiName1)
				}
			},
		},
		{
			name: "rename pugi 2", action: mhfpacket.OperateGuildRenamePugi2, data2: covBStringBF("Poogie2"),
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.guild.PugiName2 != "Poogie2" {
					t.Errorf("name = %q", r.guild.PugiName2)
				}
			},
		},
		{
			name: "rename pugi 3 save error", action: mhfpacket.OperateGuildRenamePugi3, data2: covBStringBF("Poogie3"),
			setup: func(r *covBGuildRepo) { r.saveErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.guild.PugiName3 != "Poogie3" {
					t.Errorf("name = %q", r.guild.PugiName3)
				}
			},
		},
		{
			name: "change pugi 1", action: mhfpacket.OperateGuildChangePugi1, data1: covBUint32BF(3),
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.guild.PugiOutfit1 != 3 {
					t.Errorf("outfit = %d", r.guild.PugiOutfit1)
				}
			},
		},
		{
			name: "change pugi 2", action: mhfpacket.OperateGuildChangePugi2, data1: covBUint32BF(4),
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.guild.PugiOutfit2 != 4 {
					t.Errorf("outfit = %d", r.guild.PugiOutfit2)
				}
			},
		},
		{
			name: "change pugi 3 save error", action: mhfpacket.OperateGuildChangePugi3, data1: covBUint32BF(5),
			setup: func(r *covBGuildRepo) { r.saveErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.guild.PugiOutfit3 != 5 {
					t.Errorf("outfit = %d", r.guild.PugiOutfit3)
				}
			},
		},
		{
			name: "unlock outfit", action: mhfpacket.OperateGuildUnlockOutfit, data1: covBUint32BF(0xF0),
			setup: func(r *covBGuildRepo) { r.pugiOutfitsErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.pugiOutfits != 0xF0 {
					t.Errorf("outfits = %#x", r.pugiOutfits)
				}
			},
		},
		{
			name: "event exchange", action: mhfpacket.OperateGuildEventExchange, data1: covBUint32BF(25),
			setup: func(r *covBGuildRepo) { r.exchangeBalance = 975 },
			check: func(t *testing.T, r *covBGuildRepo, ack covBAckResult) {
				if r.exchangedRP != 25 || binary.BigEndian.Uint32(ack.data) != 975 {
					t.Errorf("exchanged=%d balance=%d", r.exchangedRP, binary.BigEndian.Uint32(ack.data))
				}
			},
		},
		{
			name: "event exchange error", action: mhfpacket.OperateGuildEventExchange, data1: covBUint32BF(25),
			setup: func(r *covBGuildRepo) { r.exchangeErr = errCovB },
			check: func(t *testing.T, r *covBGuildRepo, ack covBAckResult) {
				if binary.BigEndian.Uint32(ack.data) != 0 {
					t.Errorf("balance = %d, want 0", binary.BigEndian.Uint32(ack.data))
				}
			},
		},
		{
			name: "graduate rookie", action: mhfpacket.OperateGuildGraduateRookie,
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.removedCharID != 1 {
					t.Errorf("removed = %d, want 1", r.removedCharID)
				}
			},
		},
		{
			name: "graduate return applicant", action: mhfpacket.OperateGuildGraduateReturn,
			setup: func(r *covBGuildRepo) { r.membership.IsApplicant = true },
			check: func(t *testing.T, r *covBGuildRepo, _ covBAckResult) {
				if r.rejectedCharID != 1 {
					t.Errorf("rejected = %d, want 1", r.rejectedCharID)
				}
			},
		},
		{
			name: "unknown action", action: mhfpacket.OperateGuildUnknown,
			check: func(t *testing.T, r *covBGuildRepo, ack covBAckResult) {
				if ack.code != 0 || binary.BigEndian.Uint32(ack.data) != 0 {
					t.Errorf("ack = %+v", ack)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, repo := covBOpsFixture()
			if tt.setup != nil {
				tt.setup(repo)
			}
			s := createMockSession(1, server)
			handleMsgMhfOperateGuild(s, &mhfpacket.MsgMhfOperateGuild{
				AckHandle: 3, GuildID: 10, Action: tt.action, Data1: tt.data1, Data2: tt.data2,
			})
			ack := covBReadAck(t, s)
			if ack.handle != 3 || ack.buf {
				t.Fatalf("unexpected ack %+v", ack)
			}
			tt.check(t, repo, ack)
		})
	}
}

func TestCovB_OperateGuild_AvoidLeadership(t *testing.T) {
	for _, tc := range []struct {
		action mhfpacket.OperateGuildAction
		want   bool
	}{
		{mhfpacket.OperateGuildSetAvoidLeadershipTrue, true},
		{mhfpacket.OperateGuildSetAvoidLeadershipFalse, false},
	} {
		server, repo := covBOpsFixture()
		repo.membership.AvoidLeadership = !tc.want
		s := createMockSession(1, server)
		handleMsgMhfOperateGuild(s, &mhfpacket.MsgMhfOperateGuild{AckHandle: 1, GuildID: 10, Action: tc.action})
		if ack := covBReadAck(t, s); ack.code != 0 {
			t.Errorf("code = %d", ack.code)
		}
		if n := len(s.sendPackets); n != 0 {
			t.Errorf("%d extra packet(s) after the ACK, want exactly one ACK", n)
		}
		if len(repo.savedMembers) != 1 || repo.savedMembers[0].AvoidLeadership != tc.want {
			t.Errorf("saved members = %+v, want avoid=%v", repo.savedMembers, tc.want)
		}
	}
}

func TestCovB_OperateGuild_Donations(t *testing.T) {
	t.Run("donate rank", func(t *testing.T) {
		server, repo := covBOpsFixture()
		repo.rankRPErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfOperateGuild(s, &mhfpacket.MsgMhfOperateGuild{AckHandle: 1, GuildID: 10, Action: mhfpacket.OperateGuildDonateRank, Data1: covBUint32BF(12)})
		if ack := covBReadAck(t, s); len(ack.data) != 4 {
			t.Errorf("data = %x", ack.data)
		}
		if repo.rankRP != 12 {
			t.Errorf("rank RP = %d, want 12", repo.rankRP)
		}
	})
	t.Run("donate event", func(t *testing.T) {
		server, repo := covBOpsFixture()
		repo.eventRPErr = errCovB
		repo.dailyRPErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfOperateGuild(s, &mhfpacket.MsgMhfOperateGuild{AckHandle: 1, GuildID: 10, Action: mhfpacket.OperateGuildDonateEvent, Data1: covBUint32BF(8)})
		covBReadAck(t, s)
		if repo.eventRP != 8 || repo.dailyRP != 8 {
			t.Errorf("event=%d daily=%d, want 8/8", repo.eventRP, repo.dailyRP)
		}
	})
	t.Run("donate room no reset", func(t *testing.T) {
		server, repo := covBOpsFixture()
		repo.roomRP = 10
		repo.addRoomRPErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfOperateGuild(s, &mhfpacket.MsgMhfOperateGuild{AckHandle: 1, GuildID: 10, Action: mhfpacket.OperateGuildDonateRoom, Data1: covBUint32BF(5)})
		covBReadAck(t, s)
		if repo.addedRoomRP != 5 || repo.setRoomRP != nil {
			t.Errorf("added=%d set=%v", repo.addedRoomRP, repo.setRoomRP)
		}
	})
}

func TestCovB_DonateRP_RoomReset(t *testing.T) {
	server, repo := covBOpsFixture()
	repo.roomRP = 25
	repo.roomRPErr = errCovB
	repo.setRoomRPErr = errCovB
	repo.roomExpiryErr = errCovB
	s := createMockSession(1, server)
	out := handleDonateRP(s, 10, repo.guild, 2)
	if len(out) != 4 {
		t.Fatalf("len = %d", len(out))
	}
	if repo.setRoomRP == nil || *repo.setRoomRP != 0 {
		t.Error("room RP should be reset to 0")
	}
	if !repo.roomExpirySet {
		t.Error("room expiry should be set")
	}
	if repo.addedRoomRP != 0 {
		t.Error("AddRoomRP must not be called on reset")
	}
	// Only 5 RP (30-25) is deducted from the character's 100 RP balance.
	if got := binary.BigEndian.Uint16(out[2:4]); got != 95 {
		t.Errorf("remaining RP = %d, want 95", got)
	}
}

func TestCovB_DonateRP_ClampedToBalance(t *testing.T) {
	for _, tc := range []struct {
		name    string
		balance uint16
		ask     uint16
		want    uint16
	}{
		{"more than held", 7, 50, 7},
		{"nothing held", 0, 50, 0},
		{"within balance", 100, 30, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, repo := covBOpsFixture()
			server.charRepo.(*mockCharacterRepo).loadSaveDataData = covBSaveWithRP(tc.balance)
			s := createMockSession(1, server)
			out := handleDonateRP(s, tc.ask, repo.guild, 0)
			if repo.rankRP != tc.want {
				t.Errorf("rank RP donated = %d, want %d", repo.rankRP, tc.want)
			}
			if got := binary.BigEndian.Uint16(out[2:4]); got != tc.balance-tc.want {
				t.Errorf("remaining RP = %d, want %d", got, tc.balance-tc.want)
			}
		})
	}
}
