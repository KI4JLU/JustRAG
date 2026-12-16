package kbaccess

import (
	"strings"
	"testing"
)

// Oracle: activeMember is documented as ActiveMemberSQL("m"); the constant
// exists only so VisibleKBsCTE can stay a constant.
func TestActiveMemberConstMatchesFunc(t *testing.T) {
	if got := ActiveMemberSQL("m"); got != activeMember {
		t.Fatalf("ActiveMemberSQL(m) = %q, activeMember = %q", got, activeMember)
	}
}

// Oracle: ActiveMemberSQL's doc names VisibleKBsCTE, ManagesKBSQL and
// SharedSQL as readers that must ignore an expired kb_members row. A mirror that drops
// the condition would let an expired review grant through.
func TestMirrorsIgnoreExpiredMembership(t *testing.T) {
	for name, c := range map[string]struct{ sql, cond string }{
		"VisibleKBsCTE":            {VisibleKBsCTE, activeMember},
		"ManagesKBSQL":             {ManagesKBSQL("m.kb_id", "m.user_id"), ActiveMemberSQL("mm")},
		"SharedSQL":                {SharedSQL, ActiveMemberSQL("sm")},
		"ManagesKBSQL shared rung": {ManagesKBSQL("m.kb_id", "m.user_id"), ActiveMemberSQL("ms")},
	} {
		if !strings.Contains(c.sql, c.cond) {
			t.Errorf("%s does not apply ActiveMemberSQL", name)
		}
	}
}

// Oracle: sharedOver's doc says it is SharedSQL under other aliases, so with
// SharedSQL's own aliases it must be that string exactly.
func TestSharedOverMatchesSharedSQL(t *testing.T) {
	if got := sharedOver("kb", "sm"); got != SharedSQL {
		t.Fatalf("sharedOver(kb, sm) = %q, SharedSQL = %q", got, SharedSQL)
	}
}

// Oracle: ResolveRole's rule 2 admits a system admin on a public or shared
// KB, so both SQL mirrors of the ladder must test SharedSQL in that rule.
func TestMirrorsTestSharedForSystemAdmin(t *testing.T) {
	if !strings.Contains(VisibleKBsCTE, SharedSQL) {
		t.Error("VisibleKBsCTE does not test SharedSQL")
	}
	if !strings.Contains(ManagesKBSQL("m.kb_id", "m.user_id"), sharedOver("mk", "ms")) {
		t.Error("ManagesKBSQL does not test sharedOver(mk, ms)")
	}
}
