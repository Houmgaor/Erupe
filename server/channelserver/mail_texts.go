package channelserver

import (
	"fmt"
)

// System mail is written by the server, not by a player, so its text is ours
// to translate. The subject is the one slot with a known wire encoding — the
// mail list writes it through PaddedString(..., true), which is CP932 — so a
// language map can be resolved to the recipient's language safely. Bodies are
// read back and encoded with UTF8ToCP932 on the way out, so a map would work
// there too.
//
// Resolution happens in the mail service, when the mail is sent, because
// that is the only point where the recipient's language is known: behind the
// service sit many callers (guild operations, withdrawal notices, scout
// replies), and some run with no session at all.

// systemMailTexts are the server-generated subjects and guild bodies.
// Both languages are written out rather than derived, because a translation
// is not a transformation: the Japanese forms are the wording a Japanese
// player expects, not the English one in other characters.
//
// Bodies keep the guild name in 「」, the brackets the client font shows for a
// guild name, in both languages.
var systemMailTexts = map[string]LocalizedString{
	"accepted_subject":   systemMailSubject("Accepted!", "承認されました"),
	"accepted_body":      systemMailBody("Your application to join 「%s」 was accepted.", "「%s」への加入申請が承認されました。"),
	"rejected_subject":   systemMailSubject("Rejected", "拒否されました"),
	"rejected_body":      systemMailBody("Your application to join 「%s」 was rejected.", "「%s」への加入申請は拒否されました。"),
	"kicked_subject":     systemMailSubject("Kicked", "除名されました"),
	"kicked_body":        systemMailBody("You were kicked from 「%s」.", "「%s」から除名されました。"),
	"withdrawal_subject": systemMailSubject("Withdrawal", "脱退しました"),
	"withdrawal_body":    systemMailBody("You have withdrawn from 「%s」.", "「%s」から脱退しました。"),
}

// systemMailSubject builds a localized subject from its English and Japanese
// forms. Other languages fall back to English, matching Resolve's order.
func systemMailSubject(en, jp string) LocalizedString {
	return NewLocalizedMap(map[string]string{"en": en, "jp": jp})
}

// systemMailBody is the same for a sentence with the guild name in it. The
// template is resolved first and formatted second, so a language without a
// translation falls back as a whole sentence rather than half of one.
func systemMailBody(en, jp string) LocalizedString {
	return NewLocalizedMap(map[string]string{"en": en, "jp": jp})
}

// guildMailTexts renders the subject and body of a guild operation mail for
// one recipient's language.
//
// The fallback is English, not Resolve's default order. Resolve tries the
// requested language, then jp, then en: for a French player that would serve
// the Japanese sentence, which is worse than English for someone who cannot
// read either. A player whose language is jp still gets Japanese, because
// that is what they asked for.
func guildMailTexts(kind, guildName, lang string) (subject, body string) {
	if !englishOrJapanese(lang) {
		lang = "en"
	}
	subject = systemMailTexts[kind+"_subject"].Resolve(lang)
	if tmpl := systemMailTexts[kind+"_body"]; tmpl.IsLocalized() {
		body = fmt.Sprintf(tmpl.Resolve(lang), guildName)
	}
	return subject, body
}

// englishOrJapanese reports whether lang is one of the two languages the
// server-written mail has a form of.
func englishOrJapanese(lang string) bool {
	return lang == "en" || lang == "jp"
}
