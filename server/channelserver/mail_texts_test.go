package channelserver

import (
	"strings"
	"testing"

	cfg "erupe-ce/config"

	"go.uber.org/zap"
)

func TestGuildMailTextsResolvePerLanguage(t *testing.T) {
	cases := []struct {
		kind, lang       string
		wantSubject      string
		wantBodyContains string
	}{
		{"accepted", "en", "Accepted!", "was accepted"},
		{"accepted", "jp", "承認されました", "承認されました"},
		{"rejected", "en", "Rejected", "was rejected"},
		// fr, es and zh have no form here. The fallback is English rather
		// than Resolve's jp-first order: a French player reads English more
		// readily than Japanese.
		{"kicked", "fr", "Kicked", "were kicked"},
		{"kicked", "es", "Kicked", "were kicked"},
		{"withdrawal", "jp", "脱退しました", "脱退しました"},
	}
	for _, c := range cases {
		subject, body := guildMailTexts(c.kind, "Rathalos", c.lang)
		if subject != c.wantSubject {
			t.Errorf("%s/%s subject = %q, want %q", c.kind, c.lang, subject, c.wantSubject)
		}
		if body == "" || !contains(body, c.wantBodyContains) {
			t.Errorf("%s/%s body = %q", c.kind, c.lang, body)
		}
		// The guild name is inserted for every language, never left as a %s.
		if !contains(body, "Rathalos") || contains(body, "%s") {
			t.Errorf("%s/%s body did not format the guild name: %q", c.kind, c.lang, body)
		}
	}
}

func TestOperateMemberSendsMailInTargetLanguage(t *testing.T) {
	repo := &mockGuildRepo{
		guild:      &Guild{ID: 1, Name: "Rathalos", LeaderCharID: 10},
		membership: &GuildMember{CharID: 10, IsLeader: true},
		removeErr:  nil,
	}
	mails := &mockMailRepo{}
	svc := newTestGuildService(repo, mails)

	_, err := svc.OperateMember(10, 20, GuildMemberActionKick, "jp")
	if err != nil {
		t.Fatal(err)
	}
	if len(mails.sentMails) != 1 {
		t.Fatalf("sent %d mails", len(mails.sentMails))
	}
	if got := mails.sentMails[0].subject; got != "除名されました" {
		t.Errorf("subject = %q, want the Japanese form", got)
	}
}

func TestMailServiceLangOf(t *testing.T) {
	// No user repository: the server language is the answer.
	cfg := &cfg.Config{Language: "es"}
	svc := NewMailService(&mockMailRepo{}, nil, zap.NewNop()).
		WithLanguageSources(nil, &Server{erupeConfig: cfg})
	if got := svc.LangOf(1); got != "es" {
		t.Errorf("without a repo: %q, want es", got)
	}
	// No server either: empty, which Resolve treats as "use the fallbacks".
	bare := NewMailService(&mockMailRepo{}, nil, zap.NewNop())
	if got := bare.LangOf(1); got != "" {
		t.Errorf("bare service: %q, want empty", got)
	}
}

func contains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}
