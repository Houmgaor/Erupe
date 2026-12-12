package channelserver

import (
	"fmt"

	"go.uber.org/zap"
)

// MailService encapsulates mail-sending business logic, sitting between
// handlers/services and the MailRepo. It provides convenient methods for
// common mail patterns (system notifications, guild broadcasts, player mail)
// so callers don't need to specify boolean flags directly.
type MailService struct {
	mailRepo  MailRepo
	guildRepo GuildRepo
	logger    *zap.Logger
	// userRepo resolves the recipient's language for server-written mail. It
	// may be nil in tests that send no localized mail, in which case the
	// service falls back to the server language.
	userRepo UserRepo
	server   *Server
}

// NewMailService creates a new MailService.
func NewMailService(mr MailRepo, gr GuildRepo, log *zap.Logger) *MailService {
	return &MailService{
		mailRepo:  mr,
		guildRepo: gr,
		logger:    log,
	}
}

// WithLanguageSources gives the service what it needs to resolve a
// recipient's language: the user repository (for the stored preference) and
// the running server (for the server-wide fallback). Both are optional;
// without them server-written mail is sent in the server language.
func (svc *MailService) WithLanguageSources(ur UserRepo, srv *Server) *MailService {
	svc.userRepo = ur
	svc.server = srv
	return svc
}

// LangOf returns the language a player reads mail in: their stored choice,
// then the server default. A nil user repository, or a player who never chose
// one, yields the server language.
func (svc *MailService) LangOf(charID uint32) string {
	if svc.userRepo == nil {
		return svc.serverLang()
	}
	lang, err := svc.userRepo.GetLanguageForChar(charID)
	if err != nil || lang == "" {
		return svc.serverLang()
	}
	return lang
}

func (svc *MailService) serverLang() string {
	if svc.server == nil {
		return ""
	}
	return svc.server.erupeConfig.Language
}

// Send sends a player-to-player mail with an optional item attachment.
func (svc *MailService) Send(senderID, recipientID uint32, subject, body string, itemID, quantity uint16) error {
	return svc.mailRepo.SendMail(senderID, recipientID, subject, body, itemID, quantity, false, false)
}

// SendSystem sends a system notification mail (no item, flagged as system message).
func (svc *MailService) SendSystem(recipientID uint32, subject, body string) error {
	return svc.mailRepo.SendMail(0, recipientID, subject, body, 0, 0, false, true)
}

// SendGuildInvite sends a guild invitation mail (flagged as guild invite).
func (svc *MailService) SendGuildInvite(senderID, recipientID uint32, subject, body string) error {
	return svc.mailRepo.SendMail(senderID, recipientID, subject, body, 0, 0, true, false)
}

// BroadcastToGuild sends a mail from senderID to all members of the specified guild.
func (svc *MailService) BroadcastToGuild(senderID, guildID uint32, subject, body string) error {
	members, err := svc.guildRepo.GetMembers(guildID, false)
	if err != nil {
		return fmt.Errorf("get guild members for broadcast: %w", err)
	}
	for _, m := range members {
		if err := svc.mailRepo.SendMail(senderID, m.CharID, subject, body, 0, 0, false, false); err != nil {
			return fmt.Errorf("send guild broadcast to char %d: %w", m.CharID, err)
		}
	}
	return nil
}
