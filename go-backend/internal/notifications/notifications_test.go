package notifications

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/chatturn"
)

func TestAnnouncementEditMergesEnglishFieldsIndependently(t *testing.T) {
	for _, tc := range []struct{ patch, titleEn, textEn string }{
		{`{"text":"Korrigiert","tone":"info"}`, "Maintenance", "Please wait"},
		{`{"text":"Korrigiert","tone":"info","titleEn":""}`, "", "Please wait"},
		{`{"text":"Korrigiert","tone":"info","textEn":""}`, "Maintenance", ""},
		{`{"text":"Korrigiert","tone":"info","textEn":"  Updated  "}`, "Maintenance", "Updated"},
	} {
		var edit AnnouncementEdit
		if err := json.Unmarshal([]byte(tc.patch), &edit); err != nil {
			t.Fatal(err)
		}
		want := Announcement{Text: "Korrigiert", Tone: "info", TitleEn: tc.titleEn, TextEn: tc.textEn}
		if got := edit.merge("Maintenance", "Please wait"); got != want {
			t.Errorf("merge %s: got %+v, want %+v", tc.patch, got, want)
		}
	}
}

func TestBilingualAnnouncement(t *testing.T) {
	original := Announcement{Title: "Wartung", Text: "Bitte warten", Tone: "info"}
	translated := original
	translated.TitleEn = "Maintenance"
	if translated.key() != original.key() {
		t.Fatal("an English title alone must not rebroadcast the German fallback")
	}
	translated.TextEn = "Please wait"
	data := translated.data()
	if data["titleEn"] != translated.TitleEn || data["textEn"] != translated.TextEn || data["text"] != original.Text {
		t.Fatalf("bilingual feed data: %v", data)
	}
	edited := translated
	edited.TextEn = "Back at noon"
	if translated.key() == original.key() || translated.key() == edited.key() {
		t.Fatal("changing the translation must create a distinct broadcast")
	}
}

// Oracle: the contract's type table — every type has exactly the category
// listed there, and the announcements category is what the badge excludes.
func TestTypeCategories(t *testing.T) {
	want := map[Type]Category{
		TypeKBUpdated: CategoryTopics, TypeSourceUpdated: CategoryTopics,
		TypeKBShared: CategoryShares, TypeKBRemoved: CategoryShares, TypeKBRoleChanged: CategoryShares, TypeChatShared: CategoryShares,
		TypeIngestCompleted: CategoryProcessing, TypeIngestFailed: CategoryProcessing,
		TypeResearchCompleted: CategoryProcessing, TypeResearchFailed: CategoryProcessing,
		TypeAnnouncement: CategoryAnnouncements, TypeRelease: CategoryAnnouncements,
		TypeFeedbackReceived: CategoryTopics, TypeFeedbackResolved: CategoryTopics, TypeRatingRequested: CategoryTopics,
		TypeKBUpdateDue: CategoryTopics, TypeTechReportReceived: CategoryProcessing, TypeTechReportReviewing: CategoryProcessing, TypeTechReportResolved: CategoryProcessing,
		TypePublicationProposed: CategoryTopics, TypePublicationReviewRequest: CategoryTopics,
		TypePublicationRecommendation: CategoryTopics, TypePublicationReviewDue: CategoryTopics,
		TypePublicationAccepted: CategoryTopics, TypePublicationDeclined: CategoryTopics,
	}
	if len(AllTypes) != len(want) {
		t.Fatalf("AllTypes has %d types, contract lists %d", len(AllTypes), len(want))
	}
	for _, typ := range AllTypes {
		if got := typ.Category(); got != want[typ] {
			t.Errorf("%s: category %q, want %q", typ, got, want[typ])
		}
	}
	if got := strings.Join(announcementTypes, ","); got != "announcement,release" {
		t.Errorf("announcementTypes = %q", got)
	}
	if Type("nope").Valid() || Category("nope").Valid() || Delivery("nope").Valid() {
		t.Error("unknown values must be invalid")
	}
}

// Oracle: a cursor decodes to what was encoded; garbage is refused.
func TestCursorRoundTrip(t *testing.T) {
	c := Cursor{CreatedAt: time.Date(2026, 11, 29, 10, 0, 0, 123456000, time.UTC), ID: "6f1c2a1e-4b7d-4f7e-9a5e-0d1f2a3b4c5d"}
	got, err := DecodeCursor(c.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if !got.CreatedAt.Equal(c.CreatedAt) || got.ID != c.ID {
		t.Fatalf("round trip: got %+v, want %+v", got, c)
	}
	for _, bad := range []string{"", "!!", "bm9waXBl", c.Encode()[:10]} {
		if _, err := DecodeCursor(bad); err == nil {
			t.Errorf("DecodeCursor(%q): want error", bad)
		}
	}
}

func TestValidatePreferences(t *testing.T) {
	cases := []struct {
		name  string
		prefs []Preference
		ok    bool
	}{
		{"empty", nil, true},
		{"valid", []Preference{{TypeKBShared, DeliveryEmail}, {TypeRelease, DeliveryOff}}, true},
		{"unknown type", []Preference{{"x", DeliveryOff}}, false},
		{"unknown delivery", []Preference{{TypeKBShared, "push"}}, false},
		{"duplicate", []Preference{{TypeKBShared, DeliveryOff}, {TypeKBShared, DeliveryInApp}}, false},
		{"no setting", []Preference{{TypeTechReportReceived, DeliveryEmail}}, false},
		{"update has one", []Preference{{TypeTechReportResolved, DeliveryEmail}}, true},
	}
	for _, c := range cases {
		if err := validatePreferences(c.prefs); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

// Oracle: malformed, empty and repeated ids are dropped; the rest come back
// normalized in input order.
func TestUniqueIDs(t *testing.T) {
	a := "6F1C2A1E-4B7D-4F7E-9A5E-0D1F2A3B4C5D"
	b := "0b8e1f6a-2c3d-4e5f-8a9b-1c2d3e4f5a6b"
	got := uniqueIDs([]string{a, "", "nope", b, strings.ToLower(a)})
	if strings.Join(got, ",") != strings.ToLower(a)+","+b {
		t.Fatalf("uniqueIDs = %v", got)
	}
}

// Oracle: the contract — every type defaults to in-app; no mail goes out
// unless the user chose it.
func TestDefaultDelivery(t *testing.T) {
	for _, typ := range AllTypes {
		want := DeliveryInApp
		if got := typ.DefaultDelivery(); got != want {
			t.Errorf("%s: default %s, want %s", typ, got, want)
		}
	}
}

// Oracle: every type renders a non-empty one-line subject with the app
// name, and data values reach the body as given.
func TestRenderEmail(t *testing.T) {
	for _, typ := range AllTypes {
		n := Notification{Type: typ, Actor: &Actor{Name: "Ada"}, Data: map[string]any{
			"kbTitle": "Prüfungsordnung", "count": float64(1), "fileName": "a.pdf",
			"reason": "kaputt", "sourceName": "News", "chatTitle": "Frage",
			"title": "Wartung\nam Montag", "text": "Am Montag ist Wartung.", "linkUrl": "/status",
			"version": "v26.12.1",
		}}
		subject, body := RenderEmail(n, "JLU RAG", "https://rag.example")
		if !strings.HasPrefix(subject, "[JLU RAG] ") || strings.ContainsAny(subject, "\r\n") {
			t.Errorf("%s: subject %q", typ, subject)
		}
		if !strings.Contains(body, "https://rag.example/notifications") {
			t.Errorf("%s: body lacks the feed link: %q", typ, body)
		}
	}
	_, body := RenderEmail(Notification{Type: TypeAnnouncement, Data: map[string]any{
		"text": "x", "linkUrl": "/status", "linkLabel": "Status"}}, "A", "https://rag.example")
	if !strings.Contains(body, "Status: https://rag.example/status") {
		t.Errorf("root-relative link not made absolute: %q", body)
	}
	_, body = RenderEmail(Notification{Type: TypeIngestCompleted, Data: map[string]any{
		"kbTitle": "K", "count": float64(3)}}, "A", "")
	if !strings.Contains(body, "3 Dateien") || strings.Contains(body, "/notifications") {
		t.Errorf("coalesced ingest body: %q", body)
	}
	subject, body := RenderEmail(Notification{Type: TypeResearchCompleted, Data: map[string]any{
		"kbTitle": "K", "goal": "Klimawandel"}}, "A", "")
	if subject != "[A] Webrecherche fertig: Klimawandel" || !strings.Contains(body, "„Klimawandel“") || !strings.Contains(body, "„K“") {
		t.Errorf("research completed: %q / %q", subject, body)
	}
	_, body = RenderEmail(Notification{Type: TypeResearchCompleted, Data: map[string]any{"goal": "Klimawandel"}}, "A", "")
	if !strings.Contains(body, "liegt in deiner Bibliothek.") || strings.Contains(body, "durchsuchbar") {
		t.Errorf("research completed, library only: %q", body)
	}
	_, body = RenderEmail(Notification{Type: TypeResearchFailed, Data: map[string]any{"goal": "G", "reason": "kaputt"}}, "A", "")
	if !strings.Contains(body, "„G“ hat keinen") || !strings.Contains(body, "Grund: kaputt") {
		t.Errorf("research failed: %q", body)
	}
}

func newTestHub(t *testing.T) (*Hub, *Publisher) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	hub := NewHub(rdb)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { hub.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	// Wait until the hub's subscription is live, or early publishes vanish.
	deadline := time.Now().Add(2 * time.Second)
	for {
		n, _ := rdb.PubSubNumSub(context.Background(), Channel).Result()
		if n[Channel] > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hub did not subscribe")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return hub, NewPublisher(rdb)
}

func recv(t *testing.T, s *Subscription) message {
	t.Helper()
	select {
	case m := <-s.msgs:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("no message")
	}
	return message{}
}

// Oracle: a user message reaches only that user's streams (every one of
// them, e.g. two tabs); a broadcast reaches all; Unsubscribe removes.
func TestHubDispatch(t *testing.T) {
	hub, pub := newTestHub(t)
	ctx := context.Background()
	a1, a2, b := hub.Subscribe("a"), hub.Subscribe("a"), hub.Subscribe("b")

	pub.Created(ctx, "a", "n1")
	for _, s := range []*Subscription{a1, a2} {
		if m := recv(t, s); m.ID != "n1" {
			t.Fatalf("a: got %+v", m)
		}
	}
	pub.BroadcastCreated(ctx, "bc")
	for _, s := range []*Subscription{a1, a2, b} {
		if m := recv(t, s); !m.All || m.BroadcastID != "bc" {
			t.Fatalf("broadcast: got %+v", m)
		}
	}
	select {
	case m := <-b.msgs:
		t.Fatalf("b got a's message: %+v", m)
	default:
	}
	hub.Unsubscribe(a1)
	hub.Unsubscribe(a2)
	hub.Unsubscribe(b)
	if n := hub.count(); n != 0 {
		t.Fatalf("%d subscriptions left", n)
	}
}

// A committed chat change reaches all the owner's streams and is separate
// from notification-row and broadcast messages.
func TestHubChatTurnFanOut(t *testing.T) {
	hub, pub := newTestHub(t)
	ownerTab, ownerDevice, other := hub.Subscribe("owner"), hub.Subscribe("owner"), hub.Subscribe("other")
	pub.StatesChanged(t.Context(), []chatturn.StateChange{{
		UserID: "owner", ChatID: "chat", TurnID: "turn", Status: chatturn.Running,
	}})
	pub.Changed(t.Context(), "other")
	for _, sub := range []*Subscription{ownerTab, ownerDevice} {
		m := recv(t, sub)
		if m.Chat == nil || *m.Chat != (chatChange{ChatID: "chat", TurnID: "turn", Admission: true}) ||
			m.ID != "" || m.All || m.BroadcastID != "" || m.Refresh {
			t.Fatalf("unexpected chat turn message: %+v", m)
		}
	}
	// The second publish is a barrier on the same Redis channel.
	if m := recv(t, other); m.Chat != nil || m.UserID != "other" {
		t.Fatalf("another user received the turn: %+v", m)
	}
}

// Oracle: a stream that does not read loses messages past the buffer but is
// marked dirty, so it still refreshes its unread count.
func TestSubscriptionOverflowMarksDirty(t *testing.T) {
	s := &Subscription{msgs: make(chan message, subBuffer), dirty: make(chan struct{}, 1)}
	for i := 0; i < subBuffer+5; i++ {
		s.deliver(message{UserID: "a"})
	}
	if len(s.msgs) != subBuffer {
		t.Fatalf("buffer holds %d, want %d", len(s.msgs), subBuffer)
	}
	select {
	case <-s.dirty:
	default:
		t.Fatal("overflow did not mark the subscription dirty")
	}
}

// Oracle: one bare address with a dotted domain; display names, lists,
// spaces, header characters and overlong input are refused.
func TestParseEmail(t *testing.T) {
	cases := map[string]bool{
		"jane@example.org":               true,
		"  jane.doe+rag@uni-giessen.de ": true,
		"":                               false,
		"jane":                           false,
		"jane@localhost":                 false,
		"Jane <jane@example.org>":        false,
		"a@example.org, b@example.org":   false,
		"jane@example.org\r\nBcc: x@y.z": false,
		"ja ne@example.org":              false,
		strings.Repeat("a", 250) + "@example.org": false,
	}
	for in, want := range cases {
		if _, ok := parseEmail(in); ok != want {
			t.Errorf("parseEmail(%q) = %v, want %v", in, ok, want)
		}
	}
}

// Oracle: with e-mail configured, a malformed body or address is refused
// before the store is touched (nil store here).
func TestRequestEmailChangeRejectsBadAddress(t *testing.T) {
	h := NewHandler(nil, nil, nil, EmailOptions{Mailer: nopMailer{}, PublicURL: "http://app", AppName: "RAG"})
	for body, want := range map[string]int{`{"email":"nope"}`: 400, `{"email":""}`: 400, `{`: 400, `{"email":"Jane <j@example.org>"}`: 400, ``: 400} {
		req := httptest.NewRequest("POST", "/api/user/email", strings.NewReader(body))
		req = req.WithContext(auth.WithUser(req.Context(), &auth.Claims{ID: "6f1c2a1e-4b7d-4f7e-9a5e-0d1f2a3b4c5d"}))
		rec := httptest.NewRecorder()
		h.RequestEmailChange(rec, req)
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", body, rec.Code, want)
		}
	}
}

type nopMailer struct{}

func (nopMailer) Send(context.Context, string, string, string) error { return nil }

// Oracle: the contract's 400/404 cases are refused before any store access
// (the handler has no store here, so reaching it would panic).
func TestHandlerRejectsBadInput(t *testing.T) {
	h := NewHandler(nil, nil, nil, EmailOptions{})
	withUser := func(r *http.Request) *http.Request {
		return r.WithContext(auth.WithUser(r.Context(), &auth.Claims{ID: "6f1c2a1e-4b7d-4f7e-9a5e-0d1f2a3b4c5d"}))
	}
	cases := []struct {
		name    string
		handler http.HandlerFunc
		req     *http.Request
		status  int
	}{
		{"no user", h.List, httptest.NewRequest("GET", "/api/notifications", nil), 401},
		{"bad filter", h.List, withUser(httptest.NewRequest("GET", "/api/notifications?filter=x", nil)), 400},
		{"bad category", h.List, withUser(httptest.NewRequest("GET", "/api/notifications?category=x", nil)), 400},
		{"bad limit", h.List, withUser(httptest.NewRequest("GET", "/api/notifications?limit=x", nil)), 400},
		{"bad cursor", h.List, withUser(httptest.NewRequest("GET", "/api/notifications?before=!!", nil)), 400},
		{"bad id read", h.MarkRead, withUser(httptest.NewRequest("POST", "/api/notifications/x/read", nil)), 404},
		{"bad id delete", h.Delete, withUser(httptest.NewRequest("DELETE", "/api/notifications/x", nil)), 404},
		{"read-all unknown field", h.ReadAll, withUser(httptest.NewRequest("POST", "/api/notifications/read-all", strings.NewReader(`{"categories":"shares"}`))), 400},
		{"read-all null", h.ReadAll, withUser(httptest.NewRequest("POST", "/api/notifications/read-all", strings.NewReader(`null`))), 400},
		{"read-all null category", h.ReadAll, withUser(httptest.NewRequest("POST", "/api/notifications/read-all", strings.NewReader(`{"category":null}`))), 400},
		{"read-all empty category", h.ReadAll, withUser(httptest.NewRequest("POST", "/api/notifications/read-all", strings.NewReader(`{"category":""}`))), 400},
		{"read-all two values", h.ReadAll, withUser(httptest.NewRequest("POST", "/api/notifications/read-all", strings.NewReader(`{"category":"shares"}{}`))), 400},
		{"email confirm empty token", h.ConfirmEmailChange, withUser(httptest.NewRequest("POST", "/api/user/email/confirm", strings.NewReader(`{"token":""}`))), 400},
		{"email delivery without mailer", h.PutPreferences, withUser(httptest.NewRequest("PUT", "/api/notifications/preferences", strings.NewReader(`{"preferences":[{"type":"kb_shared","delivery":"email"}]}`))), 400},
		{"email change without mailer", h.RequestEmailChange, withUser(httptest.NewRequest("POST", "/api/user/email", strings.NewReader(`{"email":"a@example.org"}`))), 409},
		{"read-all bad category", h.ReadAll, withUser(httptest.NewRequest("POST", "/api/notifications/read-all", strings.NewReader(`{"category":"x"}`))), 400},
		{"history bad limit", h.ListAnnouncements, withUser(httptest.NewRequest("GET", "/api/admin/announcements?limit=x", nil)), 400},
		{"history bad cursor", h.ListAnnouncements, withUser(httptest.NewRequest("GET", "/api/admin/announcements?before=!!", nil)), 400},
		{"announcement edit empty text", h.EditAnnouncement, withUser(httptest.NewRequest("PATCH", "/api/admin/announcements/x", strings.NewReader(`{"text":" ","tone":"info"}`))), 400},
		{"announcement edit unknown field", h.EditAnnouncement, withUser(httptest.NewRequest("PATCH", "/api/admin/announcements/x", strings.NewReader(`{"text":"a","body":"b"}`))), 400},
		{"announcement edit trailing input", h.EditAnnouncement, withUser(httptest.NewRequest("PATCH", "/api/admin/announcements/x", strings.NewReader(`{"text":"a","tone":"info"}{}`))), 400},
		{"announcement withdraw bad id", h.WithdrawAnnouncement, withUser(httptest.NewRequest("POST", "/api/admin/announcements/x/withdraw", nil)), 404},
		{"announcement delete bad id", h.DeleteAnnouncement, withUser(httptest.NewRequest("DELETE", "/api/admin/announcements/x", nil)), 404},
		{"prefs bad json", h.PutPreferences, withUser(httptest.NewRequest("PUT", "/api/notifications/preferences", strings.NewReader(`{`))), 400},
		{"prefs bad type", h.PutPreferences, withUser(httptest.NewRequest("PUT", "/api/notifications/preferences", strings.NewReader(`{"preferences":[{"type":"x","delivery":"off"}]}`))), 400},
	}
	for _, c := range cases {
		c.req.SetPathValue("id", "x")
		rec := httptest.NewRecorder()
		c.handler(rec, c.req)
		if rec.Code != c.status {
			t.Errorf("%s: status %d, want %d (%s)", c.name, rec.Code, c.status, rec.Body.String())
		}
	}
}

// Oracle: Drain ends every stream's wait at once and is idempotent.
func TestHubDrain(t *testing.T) {
	h := NewHub(nil)
	select {
	case <-h.Draining():
		t.Fatal("draining before Drain")
	default:
	}
	h.Drain()
	h.Drain()
	select {
	case <-h.Draining():
	default:
		t.Fatal("Drain did not close the channel")
	}
}

// Oracle: sha256("abc") from FIPS 180-2's test vector.
func TestHashToken(t *testing.T) {
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got := hashToken("abc"); got != want {
		t.Fatalf("hashToken(abc) = %s", got)
	}
}

// Oracle: the ninth stream of a user evicts that user's oldest one (its
// Evicted channel closes, it gets no more messages); other users and the
// newer streams are untouched, and an evicted stream unsubscribes cleanly.
func TestHubEvictsOldest(t *testing.T) {
	hub, pub := newTestHub(t)
	subs := make([]*Subscription, 0, MaxStreamsPerUser)
	for range MaxStreamsPerUser {
		subs = append(subs, hub.Subscribe("a"))
	}
	other := hub.Subscribe("b")
	newest := hub.Subscribe("a")

	select {
	case <-subs[0].Evicted():
	default:
		t.Fatal("oldest stream not evicted")
	}
	for _, s := range append(subs[1:], newest, other) {
		select {
		case <-s.Evicted():
			t.Fatal("a newer stream or another user's was evicted")
		default:
		}
	}
	pub.Created(context.Background(), "a", "n1")
	if m := recv(t, newest); m.ID != "n1" {
		t.Fatalf("newest: got %+v", m)
	}
	select {
	case m := <-subs[0].msgs:
		t.Fatalf("evicted stream still gets messages: %+v", m)
	default:
	}
	hub.Unsubscribe(subs[0])
	if n := hub.count(); n != MaxStreamsPerUser+1 {
		t.Fatalf("count = %d, want %d", n, MaxStreamsPerUser+1)
	}
}
