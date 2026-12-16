package plugins

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	command "github.com/SafwanGanz/Sonicos/internal/commands"
	"github.com/SafwanGanz/Sonicos/internal/owner"
)

func init() {
	command.Watch(watchFAQ)

	command.Register(command.Command{
		Name:        "faq",
		Aliases:     []string{"trigger", "triggers"},
		Category:    "Group (Admins)",
		Description: "Manage zero-prefix keyword/regex auto-replies: !faq add <kw,alias> | <reply> | !faq regex <re> | <reply> | !faq list | !faq del <id|kw>",
		Handler:     faqCmd,
	})
}

var faqCooldown struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func shouldFireFAQ(groupJID, id string) bool {
	key := groupJID + "|" + id
	now := time.Now()
	faqCooldown.mu.Lock()
	defer faqCooldown.mu.Unlock()
	if faqCooldown.seen == nil {
		faqCooldown.seen = make(map[string]time.Time)
	}
	for k, exp := range faqCooldown.seen {
		if now.After(exp) {
			delete(faqCooldown.seen, k)
		}
	}
	if exp, ok := faqCooldown.seen[key]; ok && now.Before(exp) {
		return false
	}
	faqCooldown.seen[key] = now.Add(5 * time.Second)
	return true
}

func newFAQID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func faqCmd(ctx context.Context, msg command.Message, args []string, reply command.ReplyFunc) error {
	if _, ok, err := requireGroupAdmin(ctx, msg, reply, false); !ok || err != nil {
		return err
	}
	faqStore, ok := msg.ModerationStore.(command.FAQStore)
	if !ok {
		return reply(ctx, command.Reply{Text: "FAQ trigger storage is unavailable right now."})
	}
	p := botPrefix()
	if len(args) == 0 || strings.EqualFold(args[0], "list") {
		items, err := faqStore.ListFAQ(ctx, msg.Chat)
		if err != nil {
			return reply(ctx, command.Reply{Text: "Couldn't load FAQ triggers."})
		}
		if len(items) == 0 {
			return reply(ctx, command.Reply{
				Text: fmt.Sprintf("No FAQ auto-replies configured here.\nAdd one:\n• `%sfaq add rules,rule | Be respectful and no spam.`\n• `%sfaq regex (?i)price of (\\w+) | Checking {{match1}}...`", p, p),
			})
		}
		var b strings.Builder
		fmt.Fprintf(&b, "💬 *GROUP FAQ TRIGGERS (%d)*\n%s\n\n", len(items), helpMenuRule)
		for _, it := range items {
			kind := "kw"
			if it.TriggerType == "regex" {
				kind = "re"
			}
			aliasPart := ""
			if len(it.Aliases) > 0 {
				aliasPart = " _(aliases: " + strings.Join(it.Aliases, ", ") + ")_"
			}
			preview := strings.ReplaceAll(it.Response, "\n", " ")
			if len([]rune(preview)) > 60 {
				preview = string([]rune(preview)[:57]) + "..."
			}
			fmt.Fprintf(&b, "• `%s` [%s] *%s*%s\n  ↳ %s\n", it.ID, kind, it.Pattern, aliasPart, preview)
		}
		fmt.Fprintf(&b, "\nDelete: `%sfaq del <id|keyword>`", p)
		return reply(ctx, command.Reply{Text: b.String()})
	}

	sub := strings.ToLower(strings.TrimSpace(args[0]))
	switch sub {
	case "add", "keyword", "kw":
		raw := strings.TrimSpace(strings.Join(args[1:], " "))
		parts := strings.SplitN(raw, "|", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sfaq add <keyword[,alias1,alias2]> | <response>`", p)})
		}
		kwTokens := strings.Split(parts[0], ",")
		var cleaned []string
		for _, tok := range kwTokens {
			if t := strings.ToLower(strings.TrimSpace(tok)); t != "" {
				cleaned = append(cleaned, t)
			}
		}
		if len(cleaned) == 0 {
			return reply(ctx, command.Reply{Text: "Provide at least one keyword before `|`."})
		}
		item := command.FAQTrigger{
			ID:          newFAQID(),
			GroupJID:    msg.Chat,
			TriggerType: "keyword",
			Pattern:     cleaned[0],
			Aliases:     cleaned[1:],
			Response:    strings.TrimSpace(parts[1]),
			CreatedBy:   msg.Sender,
			CreatedAt:   time.Now().Unix(),
		}
		if err := faqStore.AddFAQ(ctx, item); err != nil {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ Couldn't save FAQ trigger: %v", err)})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("✅ FAQ trigger `%s` added for *%s*.", item.ID, item.Pattern)})

	case "regex", "re":
		raw := strings.TrimSpace(strings.Join(args[1:], " "))
		parts := strings.SplitN(raw, "|", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sfaq regex <pattern> | <response>`", p)})
		}
		pat := strings.TrimSpace(parts[0])
		if len(pat) > 200 {
			return reply(ctx, command.Reply{Text: "Regex pattern is too long (max 200 chars)."})
		}
		if _, err := regexp.Compile(pat); err != nil {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ Invalid regex: %v", err)})
		}
		item := command.FAQTrigger{
			ID:          newFAQID(),
			GroupJID:    msg.Chat,
			TriggerType: "regex",
			Pattern:     pat,
			Response:    strings.TrimSpace(parts[1]),
			CreatedBy:   msg.Sender,
			CreatedAt:   time.Now().Unix(),
		}
		if err := faqStore.AddFAQ(ctx, item); err != nil {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ Couldn't save regex trigger: %v", err)})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("✅ Regex FAQ trigger `%s` added.", item.ID)})

	case "del", "delete", "rm", "remove":
		target := strings.TrimSpace(strings.Join(args[1:], " "))
		if target == "" {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sfaq del <id|keyword>`", p)})
		}
		deleted, err := faqStore.DeleteFAQ(ctx, msg.Chat, target)
		if err != nil {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("❌ Couldn't delete FAQ trigger: %v", err)})
		}
		if !deleted {
			return reply(ctx, command.Reply{Text: fmt.Sprintf("No FAQ trigger matching %q was found.", target)})
		}
		return reply(ctx, command.Reply{Text: fmt.Sprintf("🗑️ Deleted FAQ trigger matching %q.", target)})

	default:
		return reply(ctx, command.Reply{Text: fmt.Sprintf("Usage: `%sfaq <add|regex|list|del>`", p)})
	}
}

type faqMatch struct {
	item       command.FAQTrigger
	isGreeting bool
	captures   []string
}

var greetingKeywords = map[string]bool{
	"hi": true, "hello": true, "hey": true, "yo": true, "hola": true, "sup": true, "wassup": true,
}

func watchFAQ(ctx context.Context, msg command.Message, reply command.ReplyFunc) error {
	if !msg.Group || msg.FromMe || msg.ModerationStore == nil || owner.IsPrivate() {
		return nil
	}
	text := strings.TrimSpace(msg.Text)
	if text == "" {
		return nil
	}
	if p := botPrefix(); p != "" && strings.HasPrefix(text, p) {
		return nil
	}
	faqStore, ok := msg.ModerationStore.(command.FAQStore)
	if !ok {
		return nil
	}
	items, err := faqStore.ListFAQ(ctx, msg.Chat)
	if err != nil || len(items) == 0 {
		return nil
	}

	normInput := normalizeFAQText(text)
	tokens := strings.Fields(normInput)
	tokenSet := make(map[string]struct{}, len(tokens))
	for _, tok := range tokens {
		tokenSet[tok] = struct{}{}
	}

	var matches []faqMatch
	for _, it := range items {
		if it.TriggerType == "regex" {
			re, err := regexp.Compile(it.Pattern)
			if err != nil {
				continue
			}
			if caps := re.FindStringSubmatch(text); len(caps) > 0 {
				matches = append(matches, faqMatch{item: it, captures: caps[1:]})
			}
			continue
		}

		candidates := append([]string{it.Pattern}, it.Aliases...)
		matched := false
		for _, cand := range candidates {
			c := normalizeFAQText(cand)
			if c == "" {
				continue
			}
			if strings.Contains(c, " ") {
				if strings.Contains(" "+normInput+" ", " "+c+" ") {
					matched = true
					break
				}
			} else if _, ok := tokenSet[c]; ok {
				matched = true
				break
			}
		}
		if matched {
			matches = append(matches, faqMatch{
				item:       it,
				isGreeting: greetingKeywords[strings.ToLower(strings.TrimSpace(it.Pattern))],
			})
		}
	}

	if len(matches) == 0 {
		return nil
	}
	// Suppress greeting-only triggers when a real FAQ intent also matched (WhatsAppInfoBot behavior).
	if len(matches) > 1 {
		var nonGreet []faqMatch
		for _, m := range matches {
			if !m.isGreeting {
				nonGreet = append(nonGreet, m)
			}
		}
		if len(nonGreet) > 0 {
			matches = nonGreet
		}
	}

	groupName := "this group"
	if msg.GroupService != nil {
		if info, gerr := msg.GroupService.GetInfo(ctx, msg.Chat); gerr == nil && strings.TrimSpace(info.Name) != "" {
			groupName = info.Name
		}
	}
	userName := strings.TrimSpace(msg.SenderName)
	if userName == "" {
		userName = "@" + jidUser(msg.Sender)
	}

	var rendered []string
	for _, m := range matches {
		if !shouldFireFAQ(msg.Chat, m.item.ID) {
			continue
		}
		out := renderFAQTemplate(m.item.Response, userName, groupName, text, m.captures)
		if out != "" {
			rendered = append(rendered, out)
		}
	}
	if len(rendered) == 0 {
		return nil
	}
	if len(rendered) == 1 {
		return reply(ctx, command.Reply{Text: rendered[0]})
	}
	var b strings.Builder
	for i, r := range rendered {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "*%d.* %s", i+1, r)
	}
	return reply(ctx, command.Reply{Text: b.String()})
}

func normalizeFAQText(s string) string {
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func renderFAQTemplate(tmpl, userName, groupName, input string, captures []string) string {
	replacer := strings.NewReplacer(
		"{{user}}", userName,
		"{{group}}", groupName,
		"{{input}}", input,
	)
	out := replacer.Replace(tmpl)
	for i, capVal := range captures {
		out = strings.ReplaceAll(out, fmt.Sprintf("{{match%d}}", i+1), capVal)
	}
	return strings.TrimSpace(out)
}
