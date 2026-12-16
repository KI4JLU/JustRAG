package kbbehavior

import (
	"encoding/json"
	"testing"
)

// withReasoningTemplate installs the built-in templates with "filecheck"
// requiring reasoning, for the length of the test.
func withReasoningTemplate(t *testing.T) {
	t.Helper()
	prev := registry.Load()
	t.Cleanup(func() { registry.Store(prev) })
	roles := make([]templateRole, len(builtinRoles))
	copy(roles, builtinRoles)
	for i := range roles {
		if roles[i].id == "filecheck" {
			roles[i].requiresReasoning = true
		}
	}
	setTemplates(roles)
}

// Oracle: developer ruling 14.12.2026 — a role can require reasoning; every
// answer in it thinks. The role is resolved as Compile resolves it: the
// chat's role, else (none, or one the KB no longer has) the KB's active role.
func TestRequiresReasoning_ResolvesTheAnsweringRole(t *testing.T) {
	withReasoningTemplate(t)
	b := Behavior{
		Version: 1, ActiveRoleID: "vwn",
		CustomRoles: []Role{
			{ID: "vwn", Name: "VWN", Prompt: "P", RequiresReasoning: true},
			{ID: "chatty", Name: "Chat", Prompt: "P"},
		},
	}
	cases := []struct {
		roleID string
		want   bool
	}{
		{"", true},          // the active role
		{"vwn", true},       // an own role that requires it
		{"chatty", false},   // an own role that does not
		{"filecheck", true}, // a template that requires it
		{"summary", false},  // a template that does not
		{"gone", true},      // a role the KB no longer has → the active role
	}
	for _, c := range cases {
		if got := RequiresReasoning(b, c.roleID); got != c.want {
			t.Errorf("RequiresReasoning(%q) = %v, want %v", c.roleID, got, c.want)
		}
	}
	b.ActiveRoleID = "chatty"
	if RequiresReasoning(b, "gone") {
		t.Error("a role the KB no longer has must fall back to the active role, which does not require reasoning")
	}
}

// Oracle: the legacy role keeps the flag through a save and a read back —
// ForStorage reduces it to id, name and description, Effective rebuilds it.
func TestRequiresReasoning_LegacyRoleRoundTrip(t *testing.T) {
	b := validBehavior()
	b.ActiveRoleID = LegacyRoleID
	b.CustomRoles[0].RequiresReasoning = true
	stored, legacy := ForStorage(b)
	raw, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !RequiresReasoning(Effective(back, legacy, "de"), "") {
		t.Error("the legacy role lost requiresReasoning on the way through storage")
	}
}

// Oracle: an own role without the setting does not require reasoning, and
// the field stays out of its JSON (stored behaviors stay byte for byte).
func TestRequiresReasoning_OffByDefaultAndOmitted(t *testing.T) {
	raw, err := json.Marshal(Role{ID: "c-1", Name: "N", Prompt: "P"})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(raw); got != `{"id":"c-1","name":"N","prompt":"P"}` {
		t.Errorf("role JSON = %s", got)
	}
	if RequiresReasoning(validBehavior(), "") {
		t.Error("a role without the setting must not require reasoning")
	}
}

func TestReasoningLevelFor(t *testing.T) {
	cases := []struct {
		level    string
		required bool
		want     string
	}{
		{"", false, ""},
		{"", true, "medium"},
		{"high", true, "high"}, // a level asked for stays
		{"low", false, "low"},
	}
	for _, c := range cases {
		if got := ReasoningLevelFor(c.level, c.required); got != c.want {
			t.Errorf("ReasoningLevelFor(%q, %v) = %q, want %q", c.level, c.required, got, c.want)
		}
	}
}

// Oracle: the catalog tells the client which template requires reasoning, so
// the chat can show the toggle as on.
func TestCatalog_ServesRequiresReasoning(t *testing.T) {
	withReasoningTemplate(t)
	for _, r := range CatalogFor("de").Roles {
		if want := r.ID == "filecheck"; r.RequiresReasoning != want {
			t.Errorf("catalog role %q requiresReasoning = %v, want %v", r.ID, r.RequiresReasoning, want)
		}
	}
}
