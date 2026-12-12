package channelserver

import (
	"testing"
	"time"
)

// --- TournamentRepository (DB) ---------------------------------------------

func TestCovA_TournamentRepository_DB(t *testing.T) {
	db := SetupTestDB(t)
	repo := NewTournamentRepository(db)
	now := time.Now().Unix()

	if got, err := repo.GetActive(now); err != nil || got != nil {
		t.Fatalf("empty GetActive = %v, %v", got, err)
	}

	var oldID, curID, futID uint32
	ins := `INSERT INTO tournaments (name, start_time, entry_end, ranking_end, reward_end) VALUES ($1, $2, $3, $4, $5) RETURNING id`
	if err := db.QueryRow(ins, "Old", now-10000, now-9000, now-8000, now+100).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ins, `{"en":"Current","jp":"現在"}`, now-100, now+100, now+200, now+300).Scan(&curID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ins, "Future", now+1000, now+2000, now+3000, now+4000).Scan(&futID); err != nil {
		t.Fatal(err)
	}

	got, err := repo.GetActive(now)
	if err != nil || got == nil {
		t.Fatalf("GetActive = %v, %v", got, err)
	}
	if got.ID != curID || got.StartTime != now-100 || got.RewardEnd != now+300 {
		t.Errorf("GetActive = %+v, want most recent started (%d)", got, curID)
	}
	if n := got.Name.Resolve("en"); n != "Current" {
		t.Errorf("localized name = %q", n)
	}

	if _, err := db.Exec(`INSERT INTO tournament_cups (tournament_id, cup_group, cup_type, unk, name, description) VALUES
		($1, 2, 1, 0, 'B', 'db'), ($1, 1, 0, 5, 'A', 'da'), ($2, 1, 1, 0, 'Other', '')`, curID, oldID); err != nil {
		t.Fatal(err)
	}
	cups, err := repo.GetCups(curID)
	if err != nil || len(cups) != 2 {
		t.Fatalf("GetCups = %v, %v", cups, err)
	}
	if cups[0].Name.Resolve("") != "B" || cups[1].Unk != 5 || cups[1].Description.Resolve("") != "da" {
		t.Errorf("cups = %+v", cups)
	}

	if _, err := db.Exec(`INSERT INTO tournament_sub_events (cup_group, event_sub_type, quest_file_id, name) VALUES
		(2, 0, 60002, 'Z'), (1, 3, 60001, 'Y'), (1, -1, 60000, 'X')`); err != nil {
		t.Fatal(err)
	}
	subs, err := repo.GetSubEvents()
	if err != nil || len(subs) != 3 {
		t.Fatalf("GetSubEvents = %v, %v", subs, err)
	}
	if subs[0].Name.Resolve("") != "X" || subs[1].QuestFileID != 60001 || subs[2].CupGroup != 2 {
		t.Errorf("sub events order = %+v", subs)
	}

	userID := CreateTestUser(t, db, "covA_tour_user")
	c1 := CreateTestCharacter(t, db, userID, "CovAOne")
	c2 := CreateTestCharacter(t, db, userID, "CovATwo")
	CreateTestGuild(t, db, c1, "CovAGuild")

	if e, err := repo.GetEntry(c1, curID); err != nil || e != nil {
		t.Errorf("GetEntry before register = %v, %v", e, err)
	}
	id1, err := repo.Register(c1, curID)
	if err != nil || id1 == 0 {
		t.Fatalf("Register = %d, %v", id1, err)
	}
	if again, err := repo.Register(c1, curID); err != nil || again != id1 {
		t.Errorf("re-Register = %d, %v; want %d", again, err, id1)
	}
	e, err := repo.GetEntry(c1, curID)
	if err != nil || e == nil || e.ID != id1 || e.CharID != c1 || e.TournamentID != curID {
		t.Errorf("GetEntry = %+v, %v", e, err)
	}
	if _, err := repo.Register(c1, 999999); err == nil {
		t.Error("Register for unknown tournament should fail (FK)")
	}

	if _, err := db.Exec(`UPDATE characters SET hr = 300, gr = 50 WHERE id = $1`, c1); err != nil {
		t.Fatal(err)
	}
	if err := repo.SubmitResult(c1, curID, 7, 1, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE tournament_results SET submitted_at = now() - interval '1 minute' WHERE char_id = $1`, c1); err != nil {
		t.Fatal(err)
	}
	if err := repo.SubmitResult(c2, curID, 7, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := repo.SubmitResult(c2, curID, 8, 1, 2); err != nil {
		t.Fatal(err)
	}
	if err := repo.SubmitResult(c1, 999999, 7, 0, 0); err == nil {
		t.Error("SubmitResult for unknown tournament should fail (FK)")
	}

	board, err := repo.GetLeaderboard(7)
	if err != nil || len(board) != 2 {
		t.Fatalf("GetLeaderboard = %v, %v", board, err)
	}
	if board[0].CharID != c1 || board[0].Rank != 1 || board[0].HR != 300 || board[0].GR != 50 || board[0].Grade != 50 ||
		board[0].CharName != "CovAOne" || board[0].GuildName != "CovAGuild" {
		t.Errorf("leader = %+v", board[0])
	}
	if board[1].CharID != c2 || board[1].Rank != 2 || board[1].GuildName != "" {
		t.Errorf("second = %+v", board[1])
	}
	if empty, err := repo.GetLeaderboard(12345); err != nil || len(empty) != 0 {
		t.Errorf("empty leaderboard = %v, %v", empty, err)
	}
}

func TestCovA_TournamentRepository_Errors(t *testing.T) {
	repo := NewTournamentRepository(covABrokenDB(t))
	if _, err := repo.GetActive(1); err == nil {
		t.Error("GetActive: expected error")
	}
	if _, err := repo.Register(1, 1); err == nil {
		t.Error("Register: expected error")
	}
	if _, err := repo.GetEntry(1, 1); err == nil {
		t.Error("GetEntry: expected error")
	}
	if err := repo.SubmitResult(1, 1, 1, 1, 1); err == nil {
		t.Error("SubmitResult: expected error")
	}
	if _, err := repo.GetLeaderboard(1); err == nil {
		t.Error("GetLeaderboard: expected error")
	}
}
