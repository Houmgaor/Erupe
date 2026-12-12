package channelserver

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jmoiron/sqlx"
)

// covBClosedGuildRepo returns a GuildRepository backed by a closed connection
// to the test database, so every query fails. Skips when no DB is available.
func covBClosedGuildRepo(t *testing.T) *GuildRepository {
	t.Helper()
	_ = SetupTestDB(t) // skips when the test DB is unavailable
	c := DefaultTestDBConfig()
	db, err := sqlx.Open("postgres", fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		c.Host, c.Port, c.User, c.Password, c.DBName,
	))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = db.Close()
	return NewGuildRepository(db)
}

func TestCovB_RepoGuild_FindOrCreateReturnGuild(t *testing.T) {
	repo, db, _, _ := setupGuildRepo(t)
	user := CreateTestUser(t, db, "covb_rookie_user")
	c1 := CreateTestCharacter(t, db, user, "Rookie1")

	id1, err := repo.FindOrCreateReturnGuild(1, "Rookie Guild %d")
	if err != nil {
		t.Fatalf("FindOrCreateReturnGuild: %v", err)
	}
	// Return guilds have leader_id = 0, so GetByID (which inner-joins the
	// leader character) cannot see them; check the row directly.
	var name string
	var returnType uint8
	var rankRP uint32
	if err := db.QueryRow(`SELECT name, return_type, rank_rp FROM guilds WHERE id=$1`, id1).
		Scan(&name, &returnType, &rankRP); err != nil {
		t.Fatalf("select guild %d: %v", id1, err)
	}
	if name != "Rookie Guild 1" || returnType != 1 || rankRP != 1200 {
		t.Errorf("guild = name %q type %d rp %d", name, returnType, rankRP)
	}

	if _, err := db.Exec(`INSERT INTO guild_characters (guild_id, character_id, order_index) VALUES ($1, $2, 1)`, id1, c1); err != nil {
		t.Fatalf("seed member: %v", err)
	}

	// Existing guild with room is reused.
	id2, err := repo.FindOrCreateReturnGuild(1, "Rookie Guild %d")
	if err != nil || id2 != id1 {
		t.Errorf("second lookup = %d, %v; want %d", id2, err, id1)
	}
	// A different return type creates its own guild.
	id3, err := repo.FindOrCreateReturnGuild(2, "Return Guild %d")
	if err != nil || id3 == id1 {
		t.Errorf("return-type 2 guild = %d, %v", id3, err)
	}
}

func TestCovB_RepoGuild_AcceptDeclineInvite(t *testing.T) {
	repo, db, guildID, leaderID := setupGuildRepo(t)
	user := CreateTestUser(t, db, "covb_invite_user")
	invited := CreateTestCharacter(t, db, user, "Invited")
	declined := CreateTestCharacter(t, db, user, "Declined")

	for _, c := range []uint32{invited, declined} {
		if err := repo.CreateInviteWithMail(guildID, c, leaderID, leaderID, c, "Invite", "Body"); err != nil {
			t.Fatalf("CreateInviteWithMail: %v", err)
		}
	}

	if err := repo.AcceptInvite(guildID, invited); err != nil {
		t.Fatalf("AcceptInvite: %v", err)
	}
	if has, err := repo.HasInvite(guildID, invited); err != nil || has {
		t.Errorf("HasInvite after accept = %v, %v", has, err)
	}
	m, err := repo.GetCharacterMembership(invited)
	if err != nil || m == nil || m.GuildID != guildID {
		t.Fatalf("membership = %+v, %v", m, err)
	}

	if err := repo.DeclineInvite(guildID, declined); err != nil {
		t.Fatalf("DeclineInvite: %v", err)
	}
	if has, err := repo.HasInvite(guildID, declined); err != nil || has {
		t.Errorf("HasInvite after decline = %v, %v", has, err)
	}
	if m, _ := repo.GetCharacterMembership(declined); m != nil {
		t.Errorf("declined character joined: %+v", m)
	}
}

func TestCovB_RepoGuild_InterceptionMaps(t *testing.T) {
	repo, _, guildID, _ := setupGuildRepo(t)

	data, err := repo.GetInterceptionMaps(guildID)
	if err != nil || len(data) != 0 {
		t.Fatalf("initial maps = %q, %v", data, err)
	}
	payload := []byte(`{"Maps":[],"Branches":[]}`)
	if err := repo.SaveInterceptionMaps(guildID, payload); err != nil {
		t.Fatalf("SaveInterceptionMaps: %v", err)
	}
	data, err = repo.GetInterceptionMaps(guildID)
	if err != nil {
		t.Fatalf("GetInterceptionMaps: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("maps not persisted")
	}
	if data, err := repo.GetInterceptionMaps(999999); err != nil || data != nil {
		t.Errorf("missing guild = %q, %v; want nil, nil", data, err)
	}
}

func TestCovB_RepoGuild_ClosedDBErrors(t *testing.T) {
	repo := covBClosedGuildRepo(t)

	errCalls := map[string]func() error{
		"GetByID":                 func() error { _, err := repo.GetByID(1); return err },
		"GetByCharID":             func() error { _, err := repo.GetByCharID(1); return err },
		"ListAll":                 func() error { _, err := repo.ListAll(); return err },
		"Create":                  func() error { _, err := repo.Create(1, "x"); return err },
		"FindOrCreateReturnGuild": func() error { _, err := repo.FindOrCreateReturnGuild(1, "R %d"); return err },
		"AddMember":               func() error { return repo.AddMember(1, 1) },
		"Disband":                 func() error { return repo.Disband(1) },
		"AcceptApplication":       func() error { return repo.AcceptApplication(1, 1) },
		"CreateInviteWithMail":    func() error { return repo.CreateInviteWithMail(1, 2, 3, 3, 2, "s", "b") },
		"HasInvite":               func() error { _, err := repo.HasInvite(1, 1); return err },
		"AcceptInvite":            func() error { return repo.AcceptInvite(1, 1) },
		"DeclineInvite":           func() error { return repo.DeclineInvite(1, 1) },
		"ArrangeCharacters":       func() error { return repo.ArrangeCharacters([]uint32{1}) },
		"GetApplication":          func() error { _, err := repo.GetApplication(1, 1, GuildApplicationTypeApplied); return err },
		"HasApplication":          func() error { _, err := repo.HasApplication(1, 1); return err },
		"GetItemBox":              func() error { _, err := repo.GetItemBox(1); return err },
		"GetInterceptionMaps":     func() error { _, err := repo.GetInterceptionMaps(1); return err },
		"SaveInterceptionMaps":    func() error { return repo.SaveInterceptionMaps(1, []byte("{}")) },
		"GetMembers":              func() error { _, err := repo.GetMembers(1, false); return err },
		"GetCharacterMembership":  func() error { _, err := repo.GetCharacterMembership(1); return err },
		"ListInvites":             func() error { _, err := repo.ListInvites(1); return err },
	}
	for name, call := range errCalls {
		if err := call(); err == nil {
			t.Errorf("%s: expected error on closed DB", name)
		}
	}
}

func TestCovB_RepoGuild_GetApplicationFound(t *testing.T) {
	repo, db, guildID, leaderID := setupGuildRepo(t)
	user := CreateTestUser(t, db, "covb_app_user")
	applicant := CreateTestCharacter(t, db, user, "Applicant")
	if err := repo.CreateApplication(guildID, applicant, leaderID, GuildApplicationTypeInvited); err != nil {
		t.Fatalf("CreateApplication: %v", err)
	}
	app, err := repo.GetApplication(guildID, applicant, GuildApplicationTypeInvited)
	if err != nil || app == nil {
		t.Fatalf("GetApplication = %+v, %v", app, err)
	}
	if app.ActorID != leaderID {
		t.Errorf("actor = %d, want %d", app.ActorID, leaderID)
	}
	if app2, err := repo.GetApplication(guildID, applicant, GuildApplicationTypeApplied); err != nil || app2 != nil {
		t.Errorf("wrong type lookup = %+v, %v", app2, err)
	}
}

func TestCovB_RepoGuild_AddMember(t *testing.T) {
	repo, db, _, _ := setupGuildRepo(t)
	user := CreateTestUser(t, db, "covb_addmember_user")
	c1 := CreateTestCharacter(t, db, user, "Joiner1")
	c2 := CreateTestCharacter(t, db, user, "Joiner2")
	guildID, err := repo.FindOrCreateReturnGuild(2, "Return %d")
	if err != nil {
		t.Fatalf("FindOrCreateReturnGuild: %v", err)
	}

	if err := repo.AddMember(guildID, c1); err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	if err := repo.AddMember(guildID, c2); err != nil {
		t.Fatalf("AddMember: %v", err)
	}
	// Re-entering the same guild is a no-op.
	if err := repo.AddMember(guildID, c1); err != nil {
		t.Fatalf("AddMember (again): %v", err)
	}
	members, err := repo.GetMembers(guildID, false)
	if err != nil || len(members) != 2 {
		t.Fatalf("members = %d, %v", len(members), err)
	}

	// A member of another guild is refused rather than silently kept.
	other, err := repo.FindOrCreateReturnGuild(1, "Rookie %d")
	if err != nil {
		t.Fatalf("FindOrCreateReturnGuild(rookie): %v", err)
	}
	if err := repo.AddMember(other, c1); !errors.Is(err, ErrAlreadyInOtherGuild) {
		t.Errorf("AddMember(other guild) = %v, want ErrAlreadyInOtherGuild", err)
	}

	// The leaderless return guild is visible to the lookups.
	g, err := repo.GetByID(guildID)
	if err != nil || g == nil {
		t.Fatalf("GetByID(return guild) = %+v, %v", g, err)
	}
	if g.Name != "Return 1" || g.LeaderName != "" || g.MemberCount != 2 {
		t.Errorf("return guild = name %q leader %q members %d", g.Name, g.LeaderName, g.MemberCount)
	}
	if g, err := repo.GetByCharID(c2); err != nil || g == nil || g.ID != guildID {
		t.Errorf("GetByCharID(member) = %+v, %v; want guild %d", g, err, guildID)
	}
	all, err := repo.ListAll()
	if err != nil {
		t.Fatalf("ListAll: %v", err)
	}
	found := false
	for _, lg := range all {
		found = found || lg.ID == guildID
	}
	if !found {
		t.Errorf("ListAll does not include the return guild")
	}
}
