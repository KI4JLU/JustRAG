package chat

import "testing"

// Oracle: feedbackTranscript's doc — an unthreaded chat is reconstructed only
// when its messages alternate question and answer, beginning with a question
// and ending with the rated answer; every other shape is ambiguous.
func TestUnambiguousLegacy(t *testing.T) {
	rows := func(roles ...string) []transcriptRow {
		out := make([]transcriptRow, len(roles))
		for i, r := range roles {
			out[i] = transcriptRow{Role: r}
		}
		return out
	}
	for _, c := range []struct {
		name  string
		roles []string
		want  bool
	}{
		{"one turn", []string{"user", "ai"}, true},
		{"two turns", []string{"user", "ai", "user", "ai"}, true},
		{"answer alone", []string{"ai"}, false},
		{"two answers in a row", []string{"user", "ai", "ai"}, false},
		{"two questions in a row", []string{"user", "user", "ai"}, false},
		{"starts with an answer", []string{"ai", "user", "ai"}, false},
		{"another role", []string{"system", "ai"}, false},
		{"empty", nil, false},
	} {
		if got := unambiguousLegacy(rows(c.roles...)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
