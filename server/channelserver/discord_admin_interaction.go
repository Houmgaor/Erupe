package channelserver

import (
	"strings"

	"github.com/bwmarrin/discordgo"
)

// onAdminInteraction handles the administration slash commands. It is a
// separate handler so a server that never configures an admin key still gets
// the link/password commands untouched.
func (s *Server) onAdminInteraction(ds *discordgo.Session, i *discordgo.InteractionCreate) {
	if i.Type != discordgo.InteractionApplicationCommand {
		return
	}
	data := i.ApplicationCommandData()
	if _, isAdmin := discordAdminPermission[data.Name]; !isAdmin {
		return
	}

	respond := func(content string) {
		_ = ds.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
			Type: discordgo.InteractionResponseChannelMessageWithSource,
			Data: &discordgo.InteractionResponseData{
				Content: content,
				Flags:   discordgo.MessageFlagsEphemeral,
			},
		})
	}

	// Discord-side gate first: the API key is the server-side gate, this is
	// the human gate. Both must pass.
	if !s.discordRoleAllowed(i) {
		respond("You do not have permission to run this command.")
		return
	}

	api := s.adminClient()
	if api == nil {
		respond(errDiscordNotConfigured.Error())
		return
	}
	options := map[string]string{}
	for _, opt := range data.Options {
		switch v := opt.Value.(type) {
		case string:
			options[opt.Name] = v
		case bool:
			options[opt.Name] = "true"
			if !v {
				options[opt.Name] = "false"
			}
		}
	}
	respond(runDiscordAdminCommand(api, data.Name, options))
}

// discordRoleAllowed reports whether the invoking member holds one of the
// configured admin roles. An empty list allows nobody, so a leaked API key is
// useless without a Discord identity check too.
func (s *Server) discordRoleAllowed(i *discordgo.InteractionCreate) bool {
	configured := s.erupeConfig.Discord.AdminRoleIDs
	if len(configured) == 0 {
		return false
	}
	if i.Member == nil {
		return false
	}
	allowed := make(map[string]bool, len(configured))
	for _, id := range configured {
		allowed[strings.TrimSpace(id)] = true
	}
	for _, role := range i.Member.Roles {
		if allowed[role] {
			return true
		}
	}
	return false
}

// The HTTP client must satisfy the adminAPI the command runner consumes.
var _ adminAPI = (*httpAdminAPI)(nil)
