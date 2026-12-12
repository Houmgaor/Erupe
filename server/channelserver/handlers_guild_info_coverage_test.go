package channelserver

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"erupe-ce/common/byteframe"
	cfg "erupe-ce/config"
	"erupe-ce/network/mhfpacket"
)

// ---------------------------------------------------------------------------
// handleMsgMhfInfoGuild
// ---------------------------------------------------------------------------

func covBInfoGuildFixture(mode cfg.Mode) (*Server, *covBGuildRepo) {
	server, repo := covBServer(mode)
	server.erupeConfig.GameplayOptions.ClanMemberLimits = [][]uint8{{0, 30}, {1, 200}}
	joined := time.Unix(1700000000, 0)
	repo.membership = &GuildMember{GuildID: 20, CharID: 1, IsLeader: true, OrderIndex: 1, JoinedAt: &joined}
	repo.guild = &Guild{
		ID:          20,
		Name:        "SubGuildA",
		Comment:     "hi",
		MemberCount: 4,
		RankRP:      200000,
		CreatedAt:   time.Unix(1600000000, 0),
		RoomExpiry:  time.Unix(1800000000, 0),
		Recruiting:  false,
		ReturnType:  1,
		AllianceID:  5,
		PugiName1:   "P1",
		Icon: &GuildIcon{Parts: []GuildIconPart{
			{Index: 1, ID: 2, Page: 3, Size: 4, Rotation: 5, Red: 6, Green: 7, Blue: 8, PosX: 9, PosY: 10},
		}},
		GuildLeader: GuildLeader{LeaderCharID: 1, LeaderName: "Boss"},
	}
	repo.applicants = []*GuildMember{
		{CharID: 50, HR: 7, GR: 3, Name: "ApplicantOne"},
		{CharID: 51, HR: 8, GR: 4, Name: "ApplicantTwo"},
	}
	repo.alliance = &GuildAlliance{
		ID:            5,
		Name:          "AllianceName",
		CreatedAt:     time.Unix(1650000000, 0),
		TotalMembers:  12,
		ParentGuildID: 10,
		SubGuild1ID:   20,
		SubGuild2ID:   30,
		ParentGuild:   Guild{ID: 10, Name: "ParentGuildN", MemberCount: 5, GuildLeader: GuildLeader{LeaderName: "ParentLdr"}},
		SubGuild1:     Guild{ID: 20, Name: "SubGuildA", MemberCount: 4, GuildLeader: GuildLeader{LeaderName: "Boss"}},
		SubGuild2:     Guild{ID: 30, Name: "SubGuildB", MemberCount: 3, GuildLeader: GuildLeader{LeaderName: "SubLdrB"}},
	}
	return server, repo
}

func TestCovB_InfoGuild_FullAlliance(t *testing.T) {
	for _, mode := range []cfg.Mode{cfg.ZZ, cfg.F5} {
		server, _ := covBInfoGuildFixture(mode)
		s := createMockSession(1, server)
		handleMsgMhfInfoGuild(s, &mhfpacket.MsgMhfInfoGuild{AckHandle: 9, GuildID: 20})
		ack := covBReadAck(t, s)
		d := ack.data
		if binary.BigEndian.Uint32(d[0:4]) != 20 || binary.BigEndian.Uint32(d[4:8]) != 1 {
			t.Fatalf("mode %v: header = %x", mode, d[:8])
		}
		if d[20] != 0x01 {
			t.Errorf("mode %v: flags = %#x, want 0x01 (not recruiting)", mode, d[20])
		}
		if role := binary.BigEndian.Uint16(d[21:23]); role != 1 {
			t.Errorf("mode %v: role = %d, want 1 (leader)", mode, role)
		}
		if joined := binary.BigEndian.Uint32(d[27:31]); joined != 1700000000 {
			t.Errorf("mode %v: joined = %d", mode, joined)
		}
		for _, want := range []string{"AllianceName", "ParentGuildN", "ParentLdr", "SubGuildB", "SubLdrB", "ApplicantOne", "ApplicantTwo"} {
			if !bytes.Contains(d, []byte(want)) {
				t.Errorf("mode %v: response missing %q", mode, want)
			}
		}
		// Trailer: icon part count, one 14-byte part, trailing 0.
		tail := d[len(d)-16:]
		if tail[0] != 1 || tail[15] != 0 {
			t.Errorf("mode %v: icon trailer = %x", mode, tail)
		}
		if binary.BigEndian.Uint16(tail[13:15]) != 10 {
			t.Errorf("mode %v: icon PosY = %d", mode, binary.BigEndian.Uint16(tail[13:15]))
		}
		// Member limit is clamped to 100.
		if !bytes.Contains(d, []byte{100, 0x00, 0x00, 0xD6, 0xD8}) {
			t.Errorf("mode %v: expected clamped limit 100 followed by room max RP 55000", mode)
		}
	}
}

func TestCovB_InfoGuild_AllianceVariants(t *testing.T) {
	t.Run("parent guild with one sub", func(t *testing.T) {
		server, repo := covBInfoGuildFixture(cfg.ZZ)
		repo.guild.ID = 10
		repo.alliance.SubGuild2ID = 0
		repo.alliance.SubGuild1ID = 20
		s := createMockSession(1, server)
		handleMsgMhfInfoGuild(s, &mhfpacket.MsgMhfInfoGuild{AckHandle: 1, GuildID: 10})
		ack := covBReadAck(t, s)
		if bytes.Contains(ack.data, []byte("SubLdrB")) {
			t.Error("sub guild 2 must not be written")
		}
		if !bytes.Contains(ack.data, []byte("AllianceName")) {
			t.Error("alliance missing")
		}
	})
	t.Run("parent guild alone", func(t *testing.T) {
		server, repo := covBInfoGuildFixture(cfg.ZZ)
		repo.guild.ID = 10
		repo.alliance.SubGuild1ID = 0
		repo.alliance.SubGuild2ID = 0
		s := createMockSession(1, server)
		handleMsgMhfInfoGuild(s, &mhfpacket.MsgMhfInfoGuild{AckHandle: 1, GuildID: 10})
		ack := covBReadAck(t, s)
		if bytes.Contains(ack.data, []byte("SubGuildB")) {
			t.Error("sub guilds must not be written")
		}
	})
	t.Run("sub guild 2", func(t *testing.T) {
		server, repo := covBInfoGuildFixture(cfg.ZZ)
		repo.guild.ID = 30
		s := createMockSession(1, server)
		handleMsgMhfInfoGuild(s, &mhfpacket.MsgMhfInfoGuild{AckHandle: 1, GuildID: 30})
		ack := covBReadAck(t, s)
		if !bytes.Contains(ack.data, []byte("SubLdrB")) {
			t.Error("sub guild 2 missing")
		}
	})
	t.Run("alliance lookup error", func(t *testing.T) {
		server, repo := covBInfoGuildFixture(cfg.ZZ)
		repo.getAllianceErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfInfoGuild(s, &mhfpacket.MsgMhfInfoGuild{AckHandle: 1, GuildID: 20})
		ack := covBReadAck(t, s)
		if bytes.Contains(ack.data, []byte("AllianceName")) {
			t.Error("alliance must be omitted on error")
		}
	})
}

func TestCovB_InfoGuild_ApplicantsHidden(t *testing.T) {
	t.Run("member cannot recruit", func(t *testing.T) {
		server, repo := covBInfoGuildFixture(cfg.ZZ)
		repo.guild.AllianceID = 0
		repo.membership = &GuildMember{GuildID: 20, CharID: 2, OrderIndex: 9}
		s := createMockSession(2, server)
		handleMsgMhfInfoGuild(s, &mhfpacket.MsgMhfInfoGuild{AckHandle: 1, GuildID: 20})
		ack := covBReadAck(t, s)
		if bytes.Contains(ack.data, []byte("ApplicantOne")) {
			t.Error("applicants must be hidden from non-recruiters")
		}
		if role := binary.BigEndian.Uint16(ack.data[21:23]); role != 2 {
			t.Errorf("role = %d, want 2 (member)", role)
		}
		if joined := binary.BigEndian.Uint32(ack.data[27:31]); joined != 0xFFFFFFFF {
			t.Errorf("joined = %#x, want sentinel", joined)
		}
	})
	t.Run("applicants error", func(t *testing.T) {
		server, repo := covBInfoGuildFixture(cfg.ZZ)
		repo.applicantsErr = errCovB
		repo.guild.Icon = nil
		repo.guild.Recruiting = true
		s := createMockSession(1, server)
		handleMsgMhfInfoGuild(s, &mhfpacket.MsgMhfInfoGuild{AckHandle: 1, GuildID: 20})
		ack := covBReadAck(t, s)
		if bytes.Contains(ack.data, []byte("ApplicantOne")) {
			t.Error("applicants must be omitted on error")
		}
		if ack.data[20] != 0 {
			t.Errorf("flags = %#x, want 0 (recruiting)", ack.data[20])
		}
		// No icon: trailer is [0 parts, 0 unk].
		if tail := ack.data[len(ack.data)-2:]; tail[0] != 0 || tail[1] != 0 {
			t.Errorf("trailer = %x", tail)
		}
	})
}

// ---------------------------------------------------------------------------
// handleMsgMhfEnumerateGuild
// ---------------------------------------------------------------------------

func covBStringBF(s string) *byteframe.ByteFrame {
	bf := byteframe.NewByteFrame()
	bf.WriteNullTerminatedBytes([]byte(s))
	_, _ = bf.Seek(0, 0)
	return bf
}

func covBUint32BF(v uint32) *byteframe.ByteFrame {
	bf := byteframe.NewByteFrame()
	bf.WriteUint32(v)
	_, _ = bf.Seek(0, 0)
	return bf
}

func covBUint16sBF(vs ...uint16) *byteframe.ByteFrame {
	bf := byteframe.NewByteFrame()
	for _, v := range vs {
		bf.WriteUint16(v)
	}
	_, _ = bf.Seek(0, 0)
	return bf
}

func covBGuildList() []*Guild {
	base := time.Unix(1600000000, 0)
	return []*Guild{
		{ID: 1, Name: "Alpha Hunters", MemberCount: 5, RankRP: 100, MainMotto: 1, SubMotto: 2, CreatedAt: base.Add(2 * time.Hour), GuildLeader: GuildLeader{LeaderCharID: 11, LeaderName: "Ann"}},
		{ID: 2, Name: "Beta Squad", MemberCount: 9, RankRP: 50, MainMotto: 1, SubMotto: 3, CreatedAt: base, Recruiting: true, GuildLeader: GuildLeader{LeaderCharID: 12, LeaderName: "Bob"}},
		{ID: 3, Name: "Gamma Hunters", MemberCount: 1, RankRP: 900, MainMotto: 4, SubMotto: 2, CreatedAt: base.Add(time.Hour), GuildLeader: GuildLeader{LeaderCharID: 13, LeaderName: "Annette"}},
	}
}

// covBEnumGuildIDs decodes a guild enumeration response into guild IDs.
func covBEnumGuildIDs(t *testing.T, data []byte) ([]uint32, bool) {
	t.Helper()
	bf := byteframe.NewByteFrameFromBytes(data)
	n := bf.ReadUint16()
	next := bf.ReadBool()
	var ids []uint32
	for i := 0; i < int(n); i++ {
		ids = append(ids, bf.ReadUint32())
		bf.ReadUint32()
		bf.ReadUint16()
		bf.ReadUint16()
		bf.ReadUint16()
		bf.ReadUint32()
		bf.ReadBytes(uint(bf.ReadUint8()))
		bf.ReadBytes(uint(bf.ReadUint8()))
		bf.ReadUint8()
		bf.ReadBool()
	}
	if bf.Err() != nil {
		t.Fatalf("decode error: %v", bf.Err())
	}
	return ids, next
}

func TestCovB_EnumerateGuild_Guilds(t *testing.T) {
	tests := []struct {
		name    string
		typ     mhfpacket.EnumerateGuildType
		sorting bool
		data1   *byteframe.ByteFrame
		data2   *byteframe.ByteFrame
		want    []uint32
	}{
		{"by name", mhfpacket.ENUMERATE_GUILD_TYPE_GUILD_NAME, false, nil, covBStringBF("Hunters"), []uint32{1, 3}},
		{"by leader name", mhfpacket.ENUMERATE_GUILD_TYPE_LEADER_NAME, false, nil, covBStringBF("Ann"), []uint32{1, 3}},
		{"by leader id", mhfpacket.ENUMERATE_GUILD_TYPE_LEADER_ID, false, covBUint32BF(12), nil, []uint32{2}},
		{"members desc", mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_MEMBERS, true, nil, nil, []uint32{2, 1, 3}},
		{"members asc", mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_MEMBERS, false, nil, nil, []uint32{3, 1, 2}},
		{"registration desc", mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_REGISTRATION, true, nil, nil, []uint32{1, 3, 2}},
		{"registration asc", mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_REGISTRATION, false, nil, nil, []uint32{2, 3, 1}},
		{"rank desc", mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_RANK, true, nil, nil, []uint32{3, 1, 2}},
		{"rank asc", mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_RANK, false, nil, nil, []uint32{2, 1, 3}},
		{"motto", mhfpacket.ENUMERATE_GUILD_TYPE_MOTTO, false, covBUint16sBF(1, 2), nil, []uint32{1}},
		{"recruiting motto", mhfpacket.ENUMERATE_GUILD_TYPE_RECRUITING, false, covBUint16sBF(1), nil, []uint32{1, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, repo := covBServer(cfg.ZZ)
			repo.guilds = covBGuildList()
			s := createMockSession(1, server)
			handleMsgMhfEnumerateGuild(s, &mhfpacket.MsgMhfEnumerateGuild{
				AckHandle: 1, Type: tt.typ, Sorting: tt.sorting, Data1: tt.data1, Data2: tt.data2,
			})
			ack := covBReadAck(t, s)
			ids, next := covBEnumGuildIDs(t, ack.data)
			if next {
				t.Error("unexpected next page")
			}
			if len(ids) != len(tt.want) {
				t.Fatalf("ids = %v, want %v", ids, tt.want)
			}
			for i := range ids {
				if ids[i] != tt.want[i] {
					t.Fatalf("ids = %v, want %v", ids, tt.want)
				}
			}
		})
	}
}

func TestCovB_EnumerateGuild_Pagination(t *testing.T) {
	server, repo := covBServer(cfg.ZZ)
	for i := 0; i < 12; i++ {
		repo.guilds = append(repo.guilds, &Guild{ID: uint32(i + 1), MemberCount: uint16(i)})
	}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateGuild(s, &mhfpacket.MsgMhfEnumerateGuild{
		AckHandle: 1, Type: mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_MEMBERS, Sorting: true,
	})
	ids, next := covBEnumGuildIDs(t, covBReadAck(t, s).data)
	if !next || len(ids) != 10 || ids[0] != 12 {
		t.Errorf("ids=%v next=%v", ids, next)
	}
}

func TestCovB_EnumerateGuild_NoResults(t *testing.T) {
	t.Run("list error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.listAllErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuild(s, &mhfpacket.MsgMhfEnumerateGuild{AckHandle: 1, Type: mhfpacket.ENUMERATE_GUILD_TYPE_ORDER_RANK})
		if ack := covBReadAck(t, s); !bytes.Equal(ack.data, []byte{0, 0, 0, 0}) {
			t.Errorf("data = %x", ack.data)
		}
	})
	t.Run("no match", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.guilds = covBGuildList()
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuild(s, &mhfpacket.MsgMhfEnumerateGuild{AckHandle: 1, Type: mhfpacket.ENUMERATE_GUILD_TYPE_GUILD_NAME, Data2: covBStringBF("zzz")})
		if ack := covBReadAck(t, s); !bytes.Equal(ack.data, []byte{0, 0, 0, 0}) {
			t.Errorf("data = %x", ack.data)
		}
	})
	t.Run("alliance list error", func(t *testing.T) {
		server, repo := covBServer(cfg.ZZ)
		repo.listAlliancesErr = errCovB
		s := createMockSession(1, server)
		handleMsgMhfEnumerateGuild(s, &mhfpacket.MsgMhfEnumerateGuild{AckHandle: 1, Type: mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_MEMBERS})
		if ack := covBReadAck(t, s); !bytes.Equal(ack.data, []byte{0, 0, 0, 0}) {
			t.Errorf("data = %x", ack.data)
		}
	})
}

func covBAllianceList() []*GuildAlliance {
	base := time.Unix(1600000000, 0)
	return []*GuildAlliance{
		{ID: 1, Name: "Red Pact", TotalMembers: 10, CreatedAt: base, ParentGuild: Guild{GuildLeader: GuildLeader{LeaderCharID: 21, LeaderName: "Rex"}}},
		{ID: 2, Name: "Blue Pact", TotalMembers: 30, CreatedAt: base.Add(2 * time.Hour), SubGuild1ID: 5, Recruiting: true, ParentGuild: Guild{GuildLeader: GuildLeader{LeaderCharID: 22, LeaderName: "Rexy"}}},
		{ID: 3, Name: "Green Union", TotalMembers: 20, CreatedAt: base.Add(time.Hour), SubGuild1ID: 6, SubGuild2ID: 7, ParentGuild: Guild{GuildLeader: GuildLeader{LeaderCharID: 23, LeaderName: "Gus"}}},
	}
}

// covBEnumAlliances decodes an alliance enumeration response into (id, guildCount) pairs.
func covBEnumAlliances(t *testing.T, data []byte) ([][2]uint32, bool) {
	t.Helper()
	bf := byteframe.NewByteFrameFromBytes(data)
	n := bf.ReadUint16()
	next := bf.ReadBool()
	var out [][2]uint32
	for i := 0; i < int(n); i++ {
		id := bf.ReadUint32()
		bf.ReadUint32()
		bf.ReadUint16()
		bf.ReadUint16()
		count := bf.ReadUint16()
		bf.ReadUint32()
		bf.ReadBytes(uint(bf.ReadUint8()))
		bf.ReadBytes(uint(bf.ReadUint8()))
		bf.ReadUint8()
		bf.ReadBool()
		out = append(out, [2]uint32{id, uint32(count)})
	}
	if bf.Err() != nil {
		t.Fatalf("decode error: %v", bf.Err())
	}
	return out, next
}

func TestCovB_EnumerateGuild_Alliances(t *testing.T) {
	tests := []struct {
		name    string
		typ     mhfpacket.EnumerateGuildType
		sorting bool
		data1   *byteframe.ByteFrame
		data2   *byteframe.ByteFrame
		want    []uint32
	}{
		{"by name", mhfpacket.ENUMERATE_ALLIANCE_TYPE_ALLIANCE_NAME, false, nil, covBStringBF("Pact"), []uint32{1, 2}},
		{"by leader name", mhfpacket.ENUMERATE_ALLIANCE_TYPE_LEADER_NAME, false, nil, covBStringBF("Rex"), []uint32{1, 2}},
		{"by leader id", mhfpacket.ENUMERATE_ALLIANCE_TYPE_LEADER_ID, false, covBUint32BF(23), nil, []uint32{3}},
		{"members desc", mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_MEMBERS, true, nil, nil, []uint32{2, 3, 1}},
		{"members asc", mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_MEMBERS, false, nil, nil, []uint32{1, 3, 2}},
		{"registration desc", mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_REGISTRATION, true, nil, nil, []uint32{2, 3, 1}},
		{"registration asc", mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_REGISTRATION, false, nil, nil, []uint32{1, 3, 2}},
	}
	wantCount := map[uint32]uint32{1: 1, 2: 2, 3: 3}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, repo := covBServer(cfg.ZZ)
			repo.alliances = covBAllianceList()
			s := createMockSession(1, server)
			handleMsgMhfEnumerateGuild(s, &mhfpacket.MsgMhfEnumerateGuild{
				AckHandle: 1, Type: tt.typ, Sorting: tt.sorting, Data1: tt.data1, Data2: tt.data2,
			})
			got, next := covBEnumAlliances(t, covBReadAck(t, s).data)
			if next {
				t.Error("unexpected next page")
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want ids %v", got, tt.want)
			}
			for i := range got {
				if got[i][0] != tt.want[i] {
					t.Fatalf("got %v, want ids %v", got, tt.want)
				}
				if got[i][1] != wantCount[got[i][0]] {
					t.Errorf("alliance %d guild count = %d, want %d", got[i][0], got[i][1], wantCount[got[i][0]])
				}
			}
		})
	}
}

func TestCovB_EnumerateGuild_AlliancePagination(t *testing.T) {
	server, repo := covBServer(cfg.ZZ)
	for i := 0; i < 11; i++ {
		repo.alliances = append(repo.alliances, &GuildAlliance{ID: uint32(i + 1), TotalMembers: uint16(i)})
	}
	s := createMockSession(1, server)
	handleMsgMhfEnumerateGuild(s, &mhfpacket.MsgMhfEnumerateGuild{
		AckHandle: 1, Type: mhfpacket.ENUMERATE_ALLIANCE_TYPE_ORDER_MEMBERS, Sorting: false,
	})
	got, next := covBEnumAlliances(t, covBReadAck(t, s).data)
	if !next || len(got) != 10 || got[0][0] != 1 {
		t.Errorf("got=%v next=%v", got, next)
	}
}
