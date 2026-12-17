package gitrepo

import (
	"bufio"
	"bytes"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// AtlasIgnoreFile is the repo-root file that excludes further paths from a
// Git source (gitignore syntax). It is read on every sync and never ingested.
const AtlasIgnoreFile = ".atlasignore"

// maxAtlasIgnoreBytes caps the .atlasignore a sync parses; a larger file
// fails the sync instead of being applied half.
const maxAtlasIgnoreBytes = 64 << 10

// repoMetaNames are the repository meta files left out of every Git source, in
// any case and at any depth.
var repoMetaNames = []string{"readme", "changelog", "license", "contributing"}

// defaultIgnoreRules keep repository meta files out of every Git source:
// dotfiles and dot-dirs (.github/, .gitlab-ci.yml, .gitignore, .atlasignore,
// …) and the repoMetaNames files: the bare name, the name with any extension
// (README.de.md) and document variants (README_en.md, LICENSE-MIT.txt). Only
// files match, and not every name with that prefix: docs/contributing/ and
// license_check.go are content. .atlasignore patterns come after them, so a
// `!pattern` there re-includes one of these.
func defaultIgnoreRules() []ignorePattern {
	var out []ignorePattern
	add := func(glob string, fileOnly bool) {
		if ip, ok := parseIgnorePattern(glob); ok {
			ip.fileOnly = fileOnly
			out = append(out, ip)
		}
	}
	add(".*", false)
	for _, name := range repoMetaNames {
		n := anyCase(name)
		add(n, true)
		add(n+".*", true)
		for _, ext := range []string{"md", "markdown", "txt", "rst"} {
			add(n+"[-_]*."+anyCase(ext), true)
		}
	}
	return out
}

// anyCase turns "readme" into "[Rr][Ee][Aa][Dd][Mm][Ee]" so a gitignore
// pattern matches the name in any letter case.
func anyCase(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteByte('[')
		b.WriteRune(unicode.ToUpper(r))
		b.WriteRune(unicode.ToLower(r))
		b.WriteByte(']')
	}
	return b.String()
}

// ignorePattern is one compiled gitignore line.
type ignorePattern struct {
	re       *regexp.Regexp
	negate   bool // `!pattern`
	dirOnly  bool // `pattern/`
	fileOnly bool // a default that never matches a directory
}

// IgnoreRules decides which repo paths a Git source leaves out: the default
// list followed by the repo's .atlasignore, with git's semantics — the last
// matching pattern wins, and a file inside an excluded directory cannot be
// re-included unless the directory is re-included first.
//
// The matcher is our own rather than go-git's plumbing/format/gitignore, which
// reads `[!x]` as a class containing '!' and stops `**/a/b` at the first `a`.
type IgnoreRules struct {
	patterns []ignorePattern
	dirs     map[string]bool // memoised directory verdicts
}

// NewIgnoreRules builds the rules from the defaults plus the content of the
// repo's .atlasignore (nil when the repo has none). Lines that do not compile
// are skipped.
func NewIgnoreRules(atlasignore []byte) *IgnoreRules {
	r := &IgnoreRules{patterns: defaultIgnoreRules(), dirs: map[string]bool{}}
	// git skips a UTF-8 byte order mark at the start of an ignore file.
	atlasignore = bytes.TrimPrefix(atlasignore, []byte("\xEF\xBB\xBF"))
	sc := bufio.NewScanner(bytes.NewReader(atlasignore))
	sc.Buffer(make([]byte, 0, 4096), maxAtlasIgnoreBytes+1)
	for sc.Scan() {
		if ip, ok := parseIgnorePattern(sc.Text()); ok {
			r.patterns = append(r.patterns, ip)
		}
	}
	return r
}

// Excluded reports whether the repo-relative file path p is left out of the
// source. .atlasignore itself is always excluded, whatever the patterns say.
func (r *IgnoreRules) Excluded(p string) bool {
	if path.Base(p) == AtlasIgnoreFile {
		return true
	}
	for i := 0; i < len(p); i++ {
		if p[i] == '/' && r.dirExcluded(p[:i]) {
			return true
		}
	}
	return r.match(p, false)
}

func (r *IgnoreRules) dirExcluded(dir string) bool {
	if v, ok := r.dirs[dir]; ok {
		return v
	}
	v := r.match(dir, true)
	r.dirs[dir] = v
	return v
}

// match applies the patterns to one path, last match wins.
func (r *IgnoreRules) match(p string, isDir bool) bool {
	for i := len(r.patterns) - 1; i >= 0; i-- {
		pt := r.patterns[i]
		if (pt.dirOnly && !isDir) || (pt.fileOnly && isDir) {
			continue
		}
		if pt.re.MatchString(p) {
			return !pt.negate
		}
	}
	return false
}

// parseIgnorePattern compiles one gitignore line. ok is false for blank
// lines, comments and lines that do not compile.
func parseIgnorePattern(line string) (ignorePattern, bool) {
	line = strings.TrimSuffix(line, "\r")
	// Trailing spaces are dropped unless escaped with a backslash.
	for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, `\ `) {
		line = line[:len(line)-1]
	}
	if line == "" || line[0] == '#' {
		return ignorePattern{}, false
	}
	var ip ignorePattern
	switch {
	case line[0] == '!':
		ip.negate = true
		line = line[1:]
	case strings.HasPrefix(line, `\!`), strings.HasPrefix(line, `\#`):
		line = line[1:]
	}
	if strings.HasSuffix(line, "/") {
		ip.dirOnly = true
		line = strings.TrimSuffix(line, "/")
	}
	if line == "" {
		return ignorePattern{}, false
	}
	// A slash at the start or in the middle anchors the pattern at the repo
	// root; without one it matches at any depth.
	anchored := strings.Contains(line, "/")
	line = strings.TrimPrefix(line, "/")

	var b strings.Builder
	b.WriteByte('^')
	if !anchored {
		b.WriteString("(?:.*/)?")
	}
	segs := strings.Split(line, "/")
	for i, seg := range segs {
		last := i == len(segs)-1
		if seg == "**" {
			if last {
				b.WriteString(".*") // everything inside
			} else {
				b.WriteString("(?:.*/)?") // zero or more directories
			}
			continue
		}
		globSegment(&b, seg)
		if !last {
			b.WriteByte('/')
		}
	}
	b.WriteByte('$')
	re, err := regexp.Compile(b.String())
	if err != nil {
		return ignorePattern{}, false
	}
	ip.re = re
	return ip, true
}

// globSegment writes the regexp for one path segment of a glob: `*` and `?`
// never cross a slash, `[...]` is a class (`[!...]` negated), `\x` is x.
func globSegment(b *strings.Builder, seg string) {
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		switch c {
		case '*':
			for i+1 < len(seg) && seg[i+1] == '*' {
				i++
			}
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		case '\\':
			if i+1 < len(seg) {
				i++
				b.WriteString(regexp.QuoteMeta(seg[i : i+1]))
			}
		case '[':
			end := classEnd(seg, i)
			if end < 0 {
				b.WriteString(`\[`)
				continue
			}
			body := seg[i+1 : end]
			b.WriteByte('[')
			if strings.HasPrefix(body, "!") || strings.HasPrefix(body, "^") {
				b.WriteString("^/")
				body = body[1:]
			}
			for j := 0; j < len(body); j++ {
				if strings.HasPrefix(body[j:], "[:") {
					if k := strings.Index(body[j+2:], ":]"); k >= 0 {
						b.WriteString(body[j : j+2+k+2]) // RE2 knows [:name:] too
						j += 2 + k + 1
						continue
					}
				}
				switch body[j] {
				case '\\':
					// An escaped member is literal, never a range or class.
					if j+1 < len(body) {
						j++
						c := body[j]
						if c < 0x80 && !unicode.IsLetter(rune(c)) && !unicode.IsDigit(rune(c)) {
							b.WriteByte('\\')
						}
						b.WriteByte(c)
					}
				case '[', ']':
					b.WriteByte('\\')
					b.WriteByte(body[j])
				default:
					b.WriteByte(body[j])
				}
			}
			b.WriteByte(']')
			i = end
		default:
			b.WriteString(regexp.QuoteMeta(seg[i : i+1]))
		}
	}
}

// classEnd returns the index of the ']' closing the class that opens at i, or
// -1. A ']' right after `[`, `[!` or `[^` is a member, not the end.
func classEnd(seg string, i int) int {
	j := i + 1
	if j < len(seg) && (seg[j] == '!' || seg[j] == '^') {
		j++
	}
	if j < len(seg) && seg[j] == ']' {
		j++
	}
	for ; j < len(seg); j++ {
		switch {
		case seg[j] == '\\':
			j++
		case strings.HasPrefix(seg[j:], "[:"):
			// A POSIX class like [:digit:] is one member.
			if k := strings.Index(seg[j+2:], ":]"); k >= 0 {
				j += 2 + k + 1
			}
		case seg[j] == ']':
			return j
		}
	}
	return -1
}
