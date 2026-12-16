package welcome

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/polymorfa/hypermeow/types"
	"github.com/polymorfa/hypermeow/types/events"
)

func TestBuildCaptionEditorialHeaderAndBrief(t *testing.T) {
	def := buildCaption("15551234567", "Programmers Hub", "Build, ship, and share code.\nBe respectful.", "", 148)
	if !strings.Contains(def, "*WELCOME TO PROGRAMMERS HUB*") {
		t.Fatalf("expected editorial uppercase group header, got %q", def)
	}
	if !strings.Contains(def, "_Glad to have you,_ *@15551234567*  ·  `MEMBER #148`") {
		t.Fatalf("expected formatted greeting with mention & member badge, got %q", def)
	}
	wantBrief := "── *About this group* ──\n_Click here →_ " + whatsappReadMore + "\n> Build, ship, and share code.\n> Be respectful."
	if !strings.Contains(def, wantBrief) {
		t.Fatalf("expected labeled brief blockquoted description, got %q", def)
	}
	if strings.Count(def, "`■ SONICOS`") != 1 || !strings.HasSuffix(def, "\n\n`■ SONICOS`") {
		t.Fatalf("expected single SONICOS footer at end of welcome caption, got %q", def)
	}
	if strings.Contains(def, "👋") {
		t.Fatalf("expected no emoji in caption, got %q", def)
	}

	defNoDesc := buildCaption("15551234567", "Test", "", "", 3)
	if strings.Contains(defNoDesc, "About this group") || strings.Contains(defNoDesc, whatsappReadMore) {
		t.Fatalf("did not expect About section or Read more separator when description is empty, got %q", defNoDesc)
	}
	if !strings.Contains(defNoDesc, "*WELCOME TO TEST*") || !strings.Contains(defNoDesc, "`MEMBER #3`") || !strings.HasSuffix(defNoDesc, "\n\n`■ SONICOS`") {
		t.Fatalf("unexpected header/badge/footer without description: %q", defNoDesc)
	}

	customWithVars := buildCaption("15551234567", "Programmers Hub", "Code daily.", "Yo {user}, welcome to {group} ({count}) — {desc}", 7)
	if customWithVars != "Yo @15551234567, welcome to Programmers Hub (#7) — Code daily." {
		t.Fatalf("unexpected custom caption with vars: %q", customWithVars)
	}

	customWithoutUser := buildCaption("15551234567", "Programmers Hub", "", "Read the pinned rules first.", 7)
	if !strings.HasPrefix(customWithoutUser, "*@15551234567*") || !strings.Contains(customWithoutUser, "Read the pinned rules first.") {
		t.Fatalf("expected auto-prepended @mention when {user} omitted, got %q", customWithoutUser)
	}
}

func TestPublicContactNameIgnoresSavedPhoneContacts(t *testing.T) {
	savedOnly := types.ContactInfo{
		Found:     true,
		FirstName: "SavedFirst",
		FullName:  "Saved Full Name",
	}
	if got := publicContactName(savedOnly); got != "" {
		t.Fatalf("expected empty public name when only saved address-book names exist, got %q", got)
	}

	withPush := types.ContactInfo{
		Found:        true,
		FirstName:    "SavedFirst",
		FullName:     "Saved Full Name",
		PushName:     "Alchemist",
		Username:     "alchemist_dev",
		BusinessName: "Alchemy Labs",
	}
	if got := publicContactName(withPush); got != "Alchemist" {
		t.Fatalf("expected PushName %q, got %q", "Alchemist", got)
	}

	usernameFallback := types.ContactInfo{
		Found:    true,
		FullName: "Saved Full Name",
		Username: "arshad_dev",
	}
	if got := publicContactName(usernameFallback); got != "arshad_dev" {
		t.Fatalf("expected Username fallback %q, got %q", "arshad_dev", got)
	}
}

func TestResolveMentionJID(t *testing.T) {
	s := &Service{}
	joinLID := types.NewJID("9988776655", types.HiddenUserServer)
	groupInfo := &types.GroupInfo{
		Participants: []types.GroupParticipant{
			{
				JID:         types.NewJID("15551234567", types.DefaultUserServer),
				PhoneNumber: types.NewJID("15551234567", types.DefaultUserServer),
				LID:         joinLID,
			},
		},
	}

	jid, user := s.resolveMentionJID(context.Background(), joinLID, groupInfo)
	if jid != "15551234567@s.whatsapp.net" || user != "15551234567" {
		t.Fatalf("expected resolved participant JID and user, got %q / %q", jid, user)
	}
}

func TestPickCardTaglinePrioritizesGroupTopic(t *testing.T) {
	info := &types.GroupInfo{
		GroupTopic: types.GroupTopic{
			Topic: "https://chat.whatsapp.com/abc123\nBuild, ship, and share code together.\nWeekly code reviews.",
		},
	}

	if got := pickCardTagline("Custom fallback text", info); got != "Build, ship, and share code together. · Weekly code reviews." {
		t.Fatalf("expected group topic lines to take priority, got %q", got)
	}
	if got := pickCardTagline("Welcome {user} to {group} — Ship cool stuff!", nil); got != "Welcome to — Ship cool stuff!" {
		t.Fatalf("unexpected custom tagline fallback: %q", got)
	}
	if got := pickCardTagline("", nil); got != "" {
		t.Fatalf("expected empty tagline when neither topic nor custom text exists, got %q", got)
	}
}

func TestIsDuplicateJoin(t *testing.T) {
	s := &Service{seen: make(map[string]time.Time)}
	evt := &events.GroupInfo{
		JID:       types.NewJID("12036301000", types.GroupServer),
		Join:      []types.JID{types.NewJID("15551234567", types.DefaultUserServer)},
		Timestamp: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
	}
	if s.isDuplicateJoin(evt) {
		t.Fatal("first join should not be marked duplicate")
	}
	if !s.isDuplicateJoin(evt) {
		t.Fatal("second identical join within window should be marked duplicate")
	}
}

func TestJoinNotifyHint(t *testing.T) {
	joiner := types.NewJID("15551234567", types.DefaultUserServer)
	otherAdmin := types.NewJID("15559990000", types.DefaultUserServer)

	// 1. Invite-link join (Sender nil)
	if got := joinNotifyHint(&events.GroupInfo{
		Notify: "Alchemist",
		Join:   []types.JID{joiner},
	}, joiner); got != "Alchemist" {
		t.Fatalf("expected invite-link Notify hint %q, got %q", "Alchemist", got)
	}

	// 2. Self-sender join (Sender == joiner)
	if got := joinNotifyHint(&events.GroupInfo{
		Notify: "Arshad",
		Sender: &joiner,
		Join:   []types.JID{joiner},
	}, joiner); got != "Arshad" {
		t.Fatalf("expected self-sender Notify hint %q, got %q", "Arshad", got)
	}

	// 3. Admin-added join (Sender == admin != joiner) must NOT attribute admin name
	if got := joinNotifyHint(&events.GroupInfo{
		Notify: "AdminName",
		Sender: &otherAdmin,
		Join:   []types.JID{joiner},
	}, joiner); got != "" {
		t.Fatalf("expected empty hint when added by another admin, got %q", got)
	}

	// 4. Multi-join (len(Join) > 1) must return empty
	if got := joinNotifyHint(&events.GroupInfo{
		Notify: "Alchemist",
		Join:   []types.JID{joiner, otherAdmin},
	}, joiner); got != "" {
		t.Fatalf("expected empty hint for multi-join event, got %q", got)
	}

	// 5. Rejects "invite" and phone-only numeric values
	for _, bad := range []string{"invite", "Invite", "15551234567", "  "} {
		if got := joinNotifyHint(&events.GroupInfo{
			Notify: bad,
			Join:   []types.JID{joiner},
		}, joiner); got != "" {
			t.Fatalf("expected empty hint for %q, got %q", bad, got)
		}
	}
}

func TestBuildGoodbyeCaption(t *testing.T) {
	def := buildGoodbyeCaption("Alchemist", "15551234567", "Builders Hub", "", 41)
	if !strings.Contains(def, "*GOODBYE FROM BUILDERS HUB*") {
		t.Fatalf("expected uppercase goodbye header, got %q", def)
	}
	if !strings.Contains(def, "_Farewell,_ *@15551234567*") || !strings.Contains(def, "41 MEMBERS LEFT") {
		t.Fatalf("expected mention and member count in default goodbye, got %q", def)
	}

	custom := buildGoodbyeCaption("Alchemist", "15551234567", "Builders Hub", "Bye {name} ({user}) from {group}, {count} left!", 41)
	if custom != "Bye Alchemist (@15551234567) from Builders Hub, 41 left!" {
		t.Fatalf("unexpected custom goodbye caption: %q", custom)
	}

	noMention := buildGoodbyeCaption("Alchemist", "", "Builders Hub", "", 0)
	if !strings.Contains(noMention, "_Farewell,_ *Alchemist*") {
		t.Fatalf("expected display-name fallback when mentionUser is empty, got %q", noMention)
	}
}

func TestResolvePublicNameUsesHintWithoutClient(t *testing.T) {
	got := (&Service{}).ResolvePublicName(context.Background(), "12345@g.us", "15551234567@s.whatsapp.net", "Arshad")
	if got != "Arshad" {
		t.Fatalf("expected hint %q without client lookup, got %q", "Arshad", got)
	}
}

func TestBuildCaptionFullDescriptionWithReadMore(t *testing.T) {
	longTopic := strings.Join([]string{
		"*DVR PROGRAMMERS — TERMS OF SERVICE*",
		"_A containment zone for builders, debuggers, and late-night shippers._",
		"*01. Critique the code, not the person.* Always keep reviews technical and constructive so people actually learn.",
		"*02. Zero Gatekeeping.* Beginners and veterans share the same floor; answer clearly instead of flexing.",
		"*03. Post context with errors.* Share minimal repros, logs, and exact stack traces instead of blurry photos.",
		"*04. No spam or sketchy drops.* Unsolicited promos and phishing links get removed immediately.",
		"*05. Keep channels tidy.* Stay roughly on-topic during active debugging threads.",
		"*06. Respect maintainers.* Do not demand ETAs or ping folks repeatedly for free support.",
		"*07. Own what you ship.* Test locally before pushing breaking changes to shared branches.",
		"*08. Final rule:* Have fun building cool software together in DVR Programmers!",
	}, "\n")

	cleaned := cleanGroupDescription(&types.GroupInfo{
		GroupTopic: types.GroupTopic{Topic: longTopic},
	}, 0)
	if strings.Contains(cleaned, "…") || !strings.Contains(cleaned, "*08. Final rule:* Have fun building cool software together in DVR Programmers!") {
		t.Fatalf("expected untruncated description, got:\n%s", cleaned)
	}

	caption := buildCaption("15551234567", "DVR Programmers", cleaned, "", 41)
	if strings.Count(caption, whatsappReadMore) != 1 {
		t.Fatalf("expected exactly 1 WhatsApp Read more marker, got %d", strings.Count(caption, whatsappReadMore))
	}
	wantFold := "── *About this group* ──\n_Click here →_ " + whatsappReadMore + "\n> *DVR PROGRAMMERS — TERMS OF SERVICE*"
	if !strings.Contains(caption, wantFold) {
		t.Fatalf("expected bold About header + Read description before Read more fold, got:\n%s", caption)
	}
	if !strings.Contains(caption, "> *08. Final rule:* Have fun building cool software together in DVR Programmers!") {
		t.Fatalf("expected final rule to be preserved in caption")
	}
	if strings.Count(caption, "`■ SONICOS`") != 1 || !strings.HasSuffix(caption, "\n\n`■ SONICOS`") {
		t.Fatalf("expected single SONICOS footer preserved at end, got:\n%s", caption)
	}

	singleLong := strings.Repeat("Build clean distributed Go services with strong observability and calm tests. ", 6)
	singleCaption := buildCaption("15551234567", "DVR Programmers", strings.TrimSpace(singleLong), "", 41)
	if strings.Count(singleCaption, whatsappReadMore) != 1 {
		t.Fatalf("expected Read more marker on single long paragraph, got %d", strings.Count(singleCaption, whatsappReadMore))
	}
	wantSingleFold := "── *About this group* ──\n_Click here →_ " + whatsappReadMore + "\n> "
	if !strings.Contains(singleCaption, wantSingleFold) {
		t.Fatalf("expected Read more header right before single long paragraph, got:\n%s", singleCaption)
	}
	if !strings.Contains(singleCaption, strings.TrimSpace(singleLong)) || !strings.HasSuffix(singleCaption, "\n\n`■ SONICOS`") {
		t.Fatalf("expected full single paragraph and footer preserved without truncation")
	}
}
