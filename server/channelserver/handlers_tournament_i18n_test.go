package channelserver

import (
	"encoding/binary"
	"testing"

	"erupe-ce/common/byteframe"
	"erupe-ce/common/pascalstring"
	"erupe-ce/common/stringsupport"
	"erupe-ce/network/mhfpacket"
)

// pascalStringAt reads a uint8-length-prefixed, null-terminated string from
// data at offset and returns it decoded from Shift-JIS together with the
// offset of the next field.
func pascalStringAt(t *testing.T, data []byte, offset int) (string, int) {
	t.Helper()
	if offset >= len(data) {
		t.Fatalf("offset %d past end of %d-byte packet", offset, len(data))
	}
	n := int(data[offset])
	end := offset + 1 + n
	if end > len(data) {
		t.Fatalf("string at %d overruns packet (%d > %d)", offset, end, len(data))
	}
	raw := data[offset+1 : end]
	if len(raw) > 0 && raw[len(raw)-1] == 0 {
		raw = raw[:len(raw)-1]
	}
	out, err := stringsupport.SJISToUTF8(raw)
	if err != nil {
		t.Fatalf("decode string at %d: %v", offset, err)
	}
	return out, end
}

// TestHandleMsgMhfInfoTournament_LocalizedNames checks that a language map
// stored in the tournaments/cups/sub-events tables is resolved with the
// session language, end to end through the packet the client receives.
func TestHandleMsgMhfInfoTournament_LocalizedNames(t *testing.T) {
	now := TimeAdjusted().Unix()
	server := createMockServer()
	server.tournamentRepo = &mockTournamentRepo{
		active: &Tournament{
			// Already running and not yet ended: state 2. Past timestamps
			// would land in the ranking period and fail validation.
			ID: 7, StartTime: now - 300, EntryEnd: now - 200, RankingEnd: now + 200, RewardEnd: now + 300,
			// Accented French text is transliterated on the wire (client font).
			Name: NewLocalizedMap(map[string]string{"jp": "闘技大会", "fr": "Tournoi des arènes"}),
		},
		subEvents: []TournamentSubEvent{{ID: 1, Name: NewLocalizedMap(map[string]string{"jp": "討伐", "fr": "Chasse"})}},
		cups:      []TournamentCup{{ID: 2, Name: NewLocalizedMap(map[string]string{"jp": "金杯", "fr": "Coupe d'or"}), Description: NewLocalizedMap(map[string]string{"jp": "説明", "fr": "Description"})}},
	}
	session := createMockSession(1, server)
	session.SetLang("fr")

	// Type 0 (EnumerateRanking) carries the tournament name; type 1
	// (InfoTournament) carries the tournament name; type 22 lists the cups.
	handleMsgMhfEnumerateRanking(session, &mhfpacket.MsgMhfEnumerateRanking{AckHandle: 1})
	data := ackPayload(t, <-session.sendPackets)
	// 4 timestamps(16) + now(4) + state(1) => tournament name
	name, off := pascalStringAt(t, data, 16+4+1)
	if name != "Tournoi des arenes" {
		t.Errorf("tournament name = %q, want the French map value", name)
	}
	off += 2             // sub-event count
	off += 4 + 2 + 2 + 4 // sub-event id, cup_group, event_sub_type, quest_file_id
	subName, off := pascalStringAt(t, data, off)
	if subName != "Chasse" {
		t.Errorf("sub-event name = %q, want Chasse", subName)
	}
	off++ // cup count
	off += 4 + 2 + 2 + 2
	cupName, off := pascalStringAt(t, data, off)
	if cupName != "Coupe d'or" {
		t.Errorf("cup name = %q, want Coupe d'or", cupName)
	}
	// The cup description is a uint16-length string.
	descLen := int(binary.BigEndian.Uint16(data[off:]))
	desc, err := stringsupport.SJISToUTF8(data[off+2 : off+2+descLen-1])
	if err != nil {
		t.Fatalf("decode description: %v", err)
	}
	if desc != "Description" {
		t.Errorf("cup description = %q, want Description", desc)
	}

	handleMsgMhfInfoTournament(session, &mhfpacket.MsgMhfInfoTournament{AckHandle: 2, QueryType: 1})
	data = ackPayload(t, <-session.sendPackets)
	// now(4) + id(4) + entryID(4) + unk(4) + registered(1) + unk(4) => name
	infoName, _ := pascalStringAt(t, data, 4+4+4+4+1+4)
	if infoName != "Tournoi des arenes" {
		t.Errorf("InfoTournament name = %q, want the French map value", infoName)
	}
}

// ackPayload strips the MsgSysAck header and returns the buffer the handler
// built: opcode(2) + ack(4) + flags(1) + status(2) + data.
func ackPayload(t *testing.T, p packet) []byte {
	t.Helper()
	const headerLen = 2 + 4 + 1 + 1 + 2
	if len(p.data) <= headerLen {
		t.Fatalf("ack packet too short: %d bytes", len(p.data))
	}
	return p.data[headerLen:]
}

// TestTournamentNamePlainFallback keeps the pre-#37 behaviour for rows that
// still hold a plain string.
func TestTournamentNamePlainFallback(t *testing.T) {
	bf := byteframe.NewByteFrame()
	cup := TournamentCup{Name: NewLocalizedPlain("Gold Cup")}
	pascalstring.Uint8(bf, cup.Name.Resolve("fr"), true)
	if got := string(bf.Data()[1 : 1+bf.Data()[0]-1]); got != "Gold Cup" {
		t.Errorf("plain name = %q, want Gold Cup", got)
	}
}
