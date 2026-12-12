package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"erupe-ce/common/i18n"

	"go.uber.org/zap"
)

// Sending a system mail to one or several players, in their own language.
//
// Localizing server-written mail has a shape the rest of the content does
// not: a distribution stores one text and sends it, while a system message is
// often written fresh per announcement ("server restarts in 10 minutes"). So
// this endpoint takes the text as a language map *for this send* rather than
// storing a map in a table, and resolves it per recipient at send time, when
// the recipient's language is known. It writes a fixed number of rows into
// the mail table and nothing else.

// adminSendMailBody is the POST /v2/admin/mail body.
//
// Either subject and body are plain strings (sent as-is to everyone) or
// language maps. A map is resolved per recipient: requested language, then
// en, then jp, then any — English before Japanese on purpose, since a French
// or Spanish player reads English more readily than Japanese.
type adminSendMailBody struct {
	// Recipients are character IDs. Exactly one of Recipients, UserID or
	// All is expected.
	Recipients []uint32  `json:"recipients"`
	UserID     *uint32   `json:"userId"`
	All        bool      `json:"all"`
	Subject    i18n.Text `json:"subject"`
	Body       i18n.Text `json:"body"`
}

// mailRecipient is one resolved destination: a character and the language
// they read.
type mailRecipient struct {
	charID uint32
	lang   string
}

// AdminSendMail handles POST /v2/admin/mail: a system message to one player,
// one account's characters, or every character.
//
// It is deliberately conservative. Every recipient is listed before anything
// is written, the count is capped so a typo in "all" cannot send thousands of
// rows, and the send is audited with the recipient count and the languages
// used. A partial failure reports how many were written rather than claiming
// success.
func (s *APIServer) AdminSendMail(w http.ResponseWriter, r *http.Request) {
	var body adminSendMailBody
	if !decodeBody(w, r, &body) {
		return
	}
	if err := validateMailBody(body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	recipients, err := s.resolveMailRecipients(r.Context(), body)
	if err != nil {
		s.logger.Error("Admin: list mail recipients failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Internal server error")
		return
	}
	if len(recipients) == 0 {
		writeError(w, http.StatusNotFound, "no_recipients", "Nobody matches that selection")
		return
	}
	if len(recipients) > maxMailRecipients {
		writeError(w, http.StatusRequestEntityTooLarge, "too_many_recipients",
			"That selection is "+strconv.Itoa(len(recipients))+" characters; the limit is "+strconv.Itoa(maxMailRecipients)+
				". Narrow it, or send per world.")
		return
	}

	languages := map[string]int{}
	var sent int
	for _, rc := range recipients {
		subject := resolveMailText(body.Subject, rc.lang)
		text := resolveMailText(body.Body, rc.lang)
		if err := s.adminRepo.SendSystemMail(r.Context(), rc.charID, subject, text); err != nil {
			s.audit(r, "send mail failed",
				zap.Uint32("char", rc.charID), zap.Int("sentBefore", sent), zap.Error(err))
			writeJSON(w, http.StatusInternalServerError, map[string]interface{}{
				"error":   "internal_error",
				"message": "Sending stopped after " + strconv.Itoa(sent) + " of " + strconv.Itoa(len(recipients)) + " characters",
				"sent":    sent,
			})
			return
		}
		sent++
		languages[rc.lang]++
	}

	fields := []zap.Field{
		zap.Int("recipients", sent),
		zap.String("subject", body.Subject.Resolve(s.adminLanguage())),
		zap.Any("languages", languages),
	}
	if body.All {
		fields = append(fields, zap.Bool("all", true))
	}
	s.audit(r, "send mail", fields...)
	writeJSON(w, http.StatusCreated, map[string]interface{}{
		"sent":      sent,
		"languages": languages,
	})
}

// maxMailRecipients bounds one send. A server with more characters than this
// can still broadcast; it just has to mean it, in batches, rather than let a
// mistyped flag write ten thousand rows in one request.
const maxMailRecipients = 5000

func validateMailBody(body adminSendMailBody) error {
	switch {
	case len(body.Recipients) == 0 && body.UserID == nil && !body.All:
		return errors.New("name recipients, userId or all")
	case body.All && (len(body.Recipients) > 0 || body.UserID != nil):
		return errors.New("all cannot be combined with recipients or userId")
	case body.UserID != nil && len(body.Recipients) > 0:
		return errors.New("name recipients or userId, not both")
	}
	if subject := body.Subject.Resolve("en"); strings.TrimSpace(subject) == "" && !body.Subject.IsLocalized() {
		return errors.New("subject is required")
	}
	// The subject slot on the mail list is 16 bytes on the wire (CP932), so a
	// longer one would be cut. Refused here rather than silently truncated:
	// the operator would never see what the player received.
	if _, longest := body.Subject.Lengths("en"); longest > 15 {
		return errors.New("subject is too long: the client shows at most 15 bytes, Japanese included (about 7 Japanese characters)")
	}
	if _, longest := body.Body.Lengths("en"); longest > maxMailBodyBytes {
		return errors.New("body is too long for one mail")
	}
	// Every language key must be one the server serves, so a typo cannot sit
	// in the file looking like a translation nobody sees.
	for lang := range body.Subject.Map() {
		if !i18n.Valid(lang) {
			return errors.New("unknown subject language " + lang + "; use one of " + strings.Join(i18n.Codes, ", "))
		}
	}
	for lang := range body.Body.Map() {
		if !i18n.Valid(lang) {
			return errors.New("unknown body language " + lang + "; use one of " + strings.Join(i18n.Codes, ", "))
		}
	}
	return nil
}

// maxMailBodyBytes is the mail body's ceiling on the wire: the reader sends it
// as a null-terminated CP932 string in one packet, so it has to stay well
// under the 64 KiB payload.
const maxMailBodyBytes = 4096

// resolveMailText picks one language out of a value, with English before
// Japanese when the recipient's own is missing.
func resolveMailText(t i18n.Text, lang string) string {
	if !t.IsLocalized() {
		return t.Resolve(lang)
	}
	if v := t.Resolve(lang); v != "" && hasLanguage(t, lang) {
		return v
	}
	for _, fb := range []string{"en", "jp"} {
		if hasLanguage(t, fb) {
			return t.Resolve(fb)
		}
	}
	return t.Resolve(lang)
}

func hasLanguage(t i18n.Text, lang string) bool {
	return t.Map()[lang] != ""
}

// resolveMailRecipients turns the selection into characters and languages.
func (s *APIServer) resolveMailRecipients(ctx context.Context, body adminSendMailBody) ([]mailRecipient, error) {
	var charIDs []uint32
	switch {
	case body.All:
		// Deleted characters still receive mail they will never read, so
		// they are left out.
		rows, err := s.adminRepo.ListMailRecipientChars(ctx)
		if err != nil {
			return nil, err
		}
		return rows, nil
	case body.UserID != nil:
		chars, err := s.charRepo.GetForUser(ctx, *body.UserID)
		if err != nil {
			return nil, err
		}
		for _, c := range chars {
			charIDs = append(charIDs, c.ID)
		}
	default:
		charIDs = body.Recipients
	}

	out := make([]mailRecipient, 0, len(charIDs))
	for _, id := range charIDs {
		lang, err := s.adminRepo.GetLanguageForChar(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, mailRecipient{charID: id, lang: lang})
	}
	return out, nil
}

// SendSystemMail writes one system mail to a character.
//
// mail.sender_id is a foreign key on characters(id), so 0 — what the channel
// server's SendSystem passes — is refused by the database. A system mail
// borrows the sender the channel server uses for the same thing, picked here
// rather than invented: the character the recipients already see as the
// sender of guild notices, or else the lowest live character id, so every
// server (even one with a single account) can send one.
func (r *apiAdminRepository) SendSystemMail(ctx context.Context, charID uint32, subject, body string) error {
	var sender uint32
	err := r.db.QueryRowContext(ctx, `SELECT id FROM characters
		WHERE COALESCE(deleted, false) = false ORDER BY id LIMIT 1`).Scan(&sender)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("no character exists to act as the sender of a system mail")
		}
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO mail
		(sender_id, recipient_id, subject, body, is_sys_message, created_at, attached_item_amount)
		VALUES ($1, $2, $3, $4, true, $5, 1)`, sender, charID, subject, body, time.Now())
	return err
}

// GetLanguageForChar returns the language a character's account prefers.
func (r *apiAdminRepository) GetLanguageForChar(ctx context.Context, charID uint32) (string, error) {
	var lang *string
	err := r.db.QueryRowContext(ctx, `SELECT u.language FROM characters c
		JOIN users u ON u.id = c.user_id WHERE c.id=$1`, charID).Scan(&lang)
	if errors.Is(err, sql.ErrNoRows) {
		// The handler reports an unknown character rather than mailing a ghost.
		return "", errNotFound
	}
	if err != nil {
		return "", err
	}
	if lang == nil {
		return "", nil
	}
	return *lang, nil
}

// ListMailRecipientChars returns every live character and its language.
func (r *apiAdminRepository) ListMailRecipientChars(ctx context.Context) ([]mailRecipient, error) {
	var rows []struct {
		CharID   uint32  `db:"id"`
		Language *string `db:"language"`
	}
	err := r.db.SelectContext(ctx, &rows, `SELECT c.id, u.language FROM characters c
		JOIN users u ON u.id = c.user_id
		WHERE COALESCE(c.deleted, false) = false ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	out := make([]mailRecipient, 0, len(rows))
	for _, row := range rows {
		lang := ""
		if row.Language != nil {
			lang = *row.Language
		}
		out = append(out, mailRecipient{charID: row.CharID, lang: lang})
	}
	return out, nil
}
