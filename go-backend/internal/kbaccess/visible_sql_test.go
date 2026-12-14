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
		"VisibleKBsCTE": {VisibleKBsCTE, activeMember},
		"ManagesKBSQL":  {ManagesKBSQL("m.kb_id", "m.user_id"), ActiveMemberSQL("mm")},
		"SharedSQL":     {SharedSQL, ActiveMemberSQL("sm")},
	} {
		if !strings.Contains(c.sql, c.cond) {
			t.Errorf("%s does not apply ActiveMemberSQL", name)
		}
	}
}
