package plugins

	import (
		"context"
		"fmt"
		"os"
		"sort"
		"strings"

		command "github.com/SafwanGanz/Sonicos/internal/commands"
	)

func init() {
	command.Register(command.Command{
		Name:        "help",
		Aliases:     []string{"menu", "commands"},
		Category:    "General",
		Description: "Show this categorized command menu",
		Handler:     help,
	})
}

const menuRule = "━━━━━━━━━━━━━━━━━━"

type menuSection struct {
	id    string
	icon  string
	title string
}

var menuSections = []menuSection{
	{"core", "⚡", "CORE"},
	{"sticker", "🎨", "STICKER ENGINE"},
	{"group", "👥", "GROUP"},
	{"admin", "🛡️", "ADMIN & SECURITY"},
	{"moderation", "🔰", "MODERATION"},
	{"download", "📡", "DOWNLOAD ENGINE"},
}

var moderationCommands = map[string]bool{
	"bansticker":       true,
	"unbansticker":     true,
	"bannedstickers":   true,
	"warnings":         true,
	"resetwarns":       true,
	"antiloud":         true,
	"antilink":         true,
	"antispam":         true,
	"antistickerflood": true,
	"shields":          true,
}

var shortDesc = map[string]string{
	"help":             "Show this command index",
	"ping":             "Live status & latency",
	"sticker":          "Image or video to sticker",
	"stdio":            "Audio or video to sound sticker",
	"dub":              "Merge media with audio into a sound sticker",
	"steal":            "Rebrand a replied sticker",
	"toimg":            "Sticker to PNG image",
	"tomp4":            "Animated sticker to MP4",
	"toaudio":          "Extract audio from sticker or video",
	"ptv":              "Media to circular video note",
	"sreact":           "Sticker reaction library",
	"tts":              "Text to speech",
	"groupinfo":        "Group metadata & settings",
	"admins":           "List and mention admins",
	"add":              "Add members by number",
	"addmode":          "Set who can add members",
	"approval":         "Toggle join approval",
	"approve":          "Approve join requests",
	"del":              "Delete quoted message",
	"demote":           "Demote admins to member",
	"ephemeral":        "Set disappearing messages",
	"hidetag":          "Mention all without tags",
	"kick":             "Remove members",
	"leave":            "Bot leaves the group",
	"link":             "Get invite link",
	"lock":             "Lock group info to admins",
	"mute":             "Restrict messaging to admins",
	"promote":          "Promote members to admin",
	"reject":           "Reject join requests",
	"requests":         "List join requests",
	"revokelink":       "Reset invite link",
	"setdesc":          "Change group description",
	"setname":          "Change group name",
	"setpp":            "Set group photo",
	"tagall":           "Mention all members",
	"unlock":           "Unlock group info",
	"unmute":           "Allow all to message",
	"welcome":          "Toggle welcome messages",
	"bansticker":       "Blacklist a sticker",
	"unbansticker":     "Remove sticker blacklist",
	"bannedstickers":   "List blacklisted stickers",
	"warnings":         "Check warning count",
	"resetwarns":       "Reset warnings to 0",
	"antiloud":         "Guard against loud audio",
	"antilink":         "Toggle link blocking",
	"antispam":         "Toggle flood protection",
	"antistickerflood": "Toggle sticker flood guard",
	"shields":          "Show moderation shields",
	"dl":               "Download from supported sites",
	"ig":               "Download Instagram media",
	"mp4":              "YouTube video to MP4",
	"mp3":              "YouTube audio to MP3",
}

func sectionFor(cmd command.Command) string {
	cat := strings.TrimSpace(cmd.Category)
	if cat == "" {
		cat = "General"
	}
	switch cat {
	case "General":
		return "core"
	case "Media & Stickers":
		return "sticker"
	case "Group (Members)":
		return "group"
	case "Media":
		return "download"
	case "Group (Admins)":
		if moderationCommands[cmd.Name] {
			return "moderation"
		}
		return "admin"
	}
	return "core"
}

func menuDescription(cmd command.Command) string {
	if d, ok := shortDesc[cmd.Name]; ok && d != "" {
		return d
	}
	d := cmd.Description
	if i := strings.Index(d, "Usage:"); i >= 0 {
		d = strings.TrimSpace(d[:i])
	}
	if i := strings.Index(d, " | "); i >= 0 {
		d = strings.TrimSpace(d[:i])
	}
	return d
}

func help(ctx context.Context, _ command.Message, _ []string, reply command.ReplyFunc) error {
	registry, err := command.Default()
	if err != nil {
		return err
	}
	prefix := strings.TrimSpace(os.Getenv("BOT_PREFIX"))
	if prefix == "" {
		prefix = "!"
	}

	commands := registry.Commands()
	grouped := make(map[string][]command.Command)
	for _, cmd := range commands {
		id := sectionFor(cmd)
		grouped[id] = append(grouped[id], cmd)
	}
	for id := range grouped {
		sort.Slice(grouped[id], func(i, j int) bool {
			return grouped[id][i].Name < grouped[id][j].Name
		})
	}

	var out strings.Builder
	out.WriteString("*SONICOS // COMMAND INDEX*\n")
	out.WriteString(menuRule + "\n")
	fmt.Fprintf(&out, "PREFIX %s • TOTAL %d\n", prefix, len(commands))

	for _, sec := range menuSections {
		cmds := grouped[sec.id]
		if len(cmds) == 0 {
			continue
		}
		out.WriteString("\n")
		fmt.Fprintf(&out, "%s *%s*\n", sec.icon, sec.title)
		for _, cmd := range cmds {
			tokens := make([]string, 0, 1+len(cmd.Aliases))
			tokens = append(tokens, prefix+cmd.Name)
			for _, a := range cmd.Aliases {
				tokens = append(tokens, prefix+a)
			}
			fmt.Fprintf(&out, "› %s — _%s_\n", strings.Join(tokens, " · "), menuDescription(cmd))
		}
	}

	out.WriteString("\n" + menuRule + "\n")
	out.WriteString("SONICOS / WHATSAPP BOT\n\n")
	out.WriteString("TIP: Reply to media when required.\n")
	out.WriteString("NOTE: Admin commands require appropriate permissions.")

	imgData, imgErr := os.ReadFile("assets/menu.jpg")
	if imgErr == nil && len(imgData) > 0 {
		return reply(ctx, command.Reply{Image: &command.ImageReply{
			Data:     imgData,
			MIMEType: "image/jpeg",
			Caption:  out.String(),
		}})
	}
	return reply(ctx, command.Reply{Text: out.String()})
}
