package sandbox

import (
	"io/fs"
	"strings"
	"unicode"
)

// SkillScript describes an argv-based Python run in a snapshot directory.
type SkillScript struct {
	Skill string   `json:"skill"`
	Path  string   `json:"path"`
	Args  []string `json:"args"`
	Stdin string   `json:"stdin"`
}

// SafeSkillPath accepts exact, portable relative paths suitable for display.
func SafeSkillPath(path string) bool {
	return path != "." && len(path) <= 240 && fs.ValidPath(path) && !strings.ContainsAny(path, ":\\") && !strings.ContainsFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) })
}

func (s SkillScript) Valid() bool {
	if !SafeSkillPath(s.Skill) || strings.Contains(s.Skill, "/") || !SafeSkillPath(s.Path) || !strings.HasSuffix(s.Path, ".py") || len(s.Args) > 64 || len(s.Stdin) > 16<<10 {
		return false
	}
	total := 0
	for _, arg := range s.Args {
		total += len(arg)
		if strings.ContainsFunc(arg, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) {
			return false
		}
	}
	return total <= 8<<10
}
func (s SkillScript) Prefix() string { return "skills/" + s.Skill + "/" }
