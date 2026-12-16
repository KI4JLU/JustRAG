package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/justrag/go-backend/internal/mcp"
)

// bashToolName is Claude's name for the shell tool. This one runs no shell:
// parseBash accepts a few file commands and nothing else.
const bashToolName = "Bash"

const (
	maxBashBytes    = 8 << 10
	maxBashCommands = 50
	maxBashArgs     = 50
)

const bashHelp = "This is no shell. It runs only mkdir [-p], ls [-l -a -R], mv, cp [-r], rm [-r -f] and pwd in " + workspaceDir +
	", joined by &&, ; or newlines, with '…' or \"…\" around names with spaces. " +
	"No cd, pipes, redirects, variables, wildcards or braces: write every path out. " +
	"Use Read to read a file, Write or Edit to change one, Glob to find files and Grep to search them. What rm deletes is gone for good."

// bashFlags are the supported commands with their one-letter options.
var bashFlags = map[string]string{"mkdir": "p", "ls": "laR", "mv": "", "cp": "rR", "rm": "rRf", "pwd": ""}

type bashCommand struct {
	name  string
	flags string
	args  []string
	// and: joined to the command before it by &&, so it runs only after a success.
	and bool
}

// bashRefused is a parse refusal. It names a fixed reason, not the command
// (errFileNotFound says why).
func bashRefused(reason string) error {
	return &mcp.VisibleError{Msg: reason + " Nothing ran. " + bashHelp}
}

type bashToken struct {
	text string
	// op is "&&", ";" or "\n" for a separator, "" for a word.
	op string
}

// bashTokens splits a command line into words and separators. Anything a
// shell would expand or redirect is refused.
func bashTokens(line string) ([]bashToken, error) {
	var out []bashToken
	var word strings.Builder
	inWord := false
	end := func() {
		if inWord {
			out = append(out, bashToken{text: word.String()})
			word.Reset()
			inWord = false
		}
	}
	runes := []rune(line)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if n := harmlessRedirect(runes[i:]); n > 0 && !inWord {
			i += n - 1
			continue
		}
		switch {
		case r == ' ' || r == '\t':
			end()
		case r == '\n':
			end()
			out = append(out, bashToken{op: "\n"})
		case r == ';':
			end()
			out = append(out, bashToken{op: ";"})
		case r == '&':
			if i+1 >= len(runes) || runes[i+1] != '&' {
				return nil, bashRefused("Background commands and redirects are not supported.")
			}
			end()
			out = append(out, bashToken{op: "&&"})
			i++
		case r == '\'' || r == '"':
			inWord = true
			closing := slices.Index(runes[i+1:], r)
			if closing < 0 {
				return nil, bashRefused("A quote is not closed.")
			}
			quoted := string(runes[i+1 : i+1+closing])
			if r == '"' && strings.ContainsAny(quoted, "$`\\") {
				return nil, bashRefused("Variables, command substitution and backslashes are not supported.")
			}
			word.WriteString(quoted)
			i += closing + 1
		case strings.ContainsRune("|<>", r):
			return nil, bashRefused("Pipes and redirects are not supported.")
		case strings.ContainsRune("$`\\()", r):
			return nil, bashRefused("Variables, command substitution, subshells and backslashes are not supported.")
		case strings.ContainsRune("*?[]{}", r), !inWord && (r == '~' || r == '#'):
			return nil, bashRefused("Wildcards, braces, ~ and comments are not supported.")
		case unicode.IsControl(r):
			return nil, bashRefused("Control characters are not supported.")
		default:
			inWord = true
			word.WriteRune(r)
		}
	}
	end()
	return out, nil
}

// harmlessRedirect returns the length of a leading 2>/dev/null or 2>&1 word.
// Models add them by habit, and they change nothing here: errors come back
// either way.
func harmlessRedirect(runes []rune) int {
	for _, s := range []string{"2>/dev/null", "2>&1"} {
		n := len(s)
		if len(runes) >= n && string(runes[:n]) == s && (len(runes) == n || strings.ContainsRune(" \t\r\n;&", runes[n])) {
			return n
		}
	}
	return 0
}

// parseBash parses the whole command line before anything runs.
func parseBash(line string) ([]bashCommand, error) {
	if len(line) > maxBashBytes {
		return nil, bashRefused("The command is too long.")
	}
	tokens, err := bashTokens(strings.ReplaceAll(line, "\r\n", "\n"))
	if err != nil {
		return nil, err
	}
	var out []bashCommand
	var words []string
	// sep is the separator before the current command, "" at the start.
	sep := ""
	flush := func() error {
		c, err := newBashCommand(words)
		if err != nil {
			return err
		}
		c.and = sep == "&&"
		out = append(out, c)
		words = nil
		return nil
	}
	for _, t := range tokens {
		if t.op == "" {
			words = append(words, t.text)
			continue
		}
		if len(words) == 0 {
			if t.op == "\n" {
				continue // a blank line, or a line break after &&
			}
			return nil, bashRefused("A command is missing before && or ;.")
		}
		if err := flush(); err != nil {
			return nil, err
		}
		sep = t.op
	}
	if len(words) > 0 {
		if err := flush(); err != nil {
			return nil, err
		}
	} else if sep == "&&" {
		return nil, bashRefused("A command is missing after &&.")
	}
	if len(out) == 0 {
		return nil, bashRefused("The command is empty.")
	}
	if len(out) > maxBashCommands {
		return nil, bashRefused(fmt.Sprintf("One call takes at most %d commands.", maxBashCommands))
	}
	return out, nil
}

func newBashCommand(words []string) (bashCommand, error) {
	c := bashCommand{name: words[0]}
	allowed, ok := bashFlags[c.name]
	if !ok {
		return c, bashRefused("A command is not supported.")
	}
	options := true
	for _, w := range words[1:] {
		switch {
		case options && w == "--":
			options = false
		case options && len(w) > 1 && w[0] == '-':
			for _, f := range w[1:] {
				if !strings.ContainsRune(allowed, f) {
					return c, bashRefused("An option of " + c.name + " is not supported.")
				}
				c.flags += string(f)
			}
		default:
			c.args = append(c.args, w)
		}
	}
	minArgs, maxArgs := 0, maxBashArgs
	switch c.name {
	case "mkdir", "rm":
		minArgs = 1
	case "mv", "cp":
		minArgs = 2
	case "pwd":
		maxArgs = 0
	}
	if len(c.args) < minArgs || len(c.args) > maxArgs {
		return c, bashRefused("The arguments of " + c.name + " are incomplete or too many.")
	}
	return c, nil
}

func (c bashCommand) has(flags string) bool { return strings.ContainsAny(c.flags, flags) }

type bashInput struct {
	Command     string `json:"command"`
	Description string `json:"description"`
	// Timeout is accepted for Claude's shape; every command is short.
	Timeout json.Number `json:"timeout"`
}

// bash runs the commands like a shell would: && after a failure skips, ; and
// a newline go on, and the last command that ran decides the outcome.
func (w *agentWorkspace) bash(ctx context.Context, raw json.RawMessage) (string, error) {
	var in bashInput
	if err := decodeToolArgs(bashToolName, raw, "command, description, timeout", &in); err != nil {
		return "", err
	}
	commands, err := parseBash(in.Command)
	if err != nil {
		return "", err
	}
	var lines, failures []string
	// Only output within the budget is kept; the rest is counted.
	budget, total := fileToolBudget-footerReserve, 0
	add := func(out []string) {
		if n := fitLines(out, budget); total == len(lines) {
			if total == 0 && len(out) > 0 {
				n = max(n, 1)
			}
			for _, l := range out[:n] {
				budget -= jsonLen(l)
			}
			lines = append(lines, out[:n]...)
		}
		total += len(out)
	}
	ok, anyRan := true, false
	for i, c := range commands {
		if c.and && !ok {
			continue
		}
		out, err := w.runBash(ctx, c)
		var v *mcp.VisibleError
		if err != nil && !errors.As(err, &v) {
			return "", err
		}
		if ok = err == nil; !ok {
			failure := fmt.Sprintf("Command %d (%s) failed: %s", i+1, c.name, v.Msg)
			failures = append(failures, failure)
			add([]string{failure})
			continue
		}
		anyRan = true
		add(out)
	}
	if !ok {
		msg := strings.Join(failures, "\n")
		if anyRan {
			msg += "\nThe other commands ran; their output is not shown."
		}
		return "", &mcp.VisibleError{Msg: msg}
	}
	if total == 0 {
		return "Done.", nil
	}
	out := strings.Join(lines, "\n")
	if len(lines) < total {
		out += fmt.Sprintf("\n[%d of %d lines shown. List a smaller directory.]", len(lines), total)
	}
	return out, nil
}

func (w *agentWorkspace) runBash(ctx context.Context, c bashCommand) ([]string, error) {
	if c.name == "pwd" {
		return []string{workspaceDir}, nil
	}
	rels := make([]string, len(c.args))
	for i, a := range c.args {
		rel, err := workspacePath(a)
		if errors.Is(err, errWorkspaceReadOnly) || errors.Is(err, errWorkspaceOutside) {
			err = visibleErrf("Bash works under %s only. /skills is read-only; use Glob and Read for it.", workspaceDir)
		}
		if err != nil {
			return nil, err
		}
		rels[i] = rel
	}
	switch c.name {
	case "mkdir":
		return nil, w.mkdir(ctx, rels, c.has("p"))
	case "ls":
		return w.ls(ctx, rels, c)
	case "rm":
		dirs := make([]bool, len(rels))
		for i, a := range c.args {
			dirs[i] = strings.HasSuffix(a, "/")
		}
		return nil, w.remove(ctx, rels, dirs, c.has("rR"), c.has("f"))
	default:
		last := len(rels) - 1
		// "notes.md/" names a directory, not the file.
		dirs := make([]bool, last)
		for i := range dirs {
			dirs[i] = strings.HasSuffix(c.args[i], "/")
		}
		return nil, w.transfer(ctx, workspaceTransfer{srcs: rels[:last], srcDirs: dirs, dst: rels[last],
			dstDir: strings.HasSuffix(c.args[last], "/"), move: c.name == "mv", recursive: c.has("rR")})
	}
}

// ls lists like ls -p: a directory's name ends with a slash.
func (w *agentWorkspace) ls(ctx context.Context, rels []string, c bashCommand) ([]string, error) {
	if len(rels) == 0 {
		rels = []string{""}
	}
	var out []string
	for i, rel := range rels {
		entries, err := w.list(ctx, rel)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 && rel != "" {
			return nil, errFileNotFound(rel)
		}
		if rel != "" && !entries[0].dir {
			out = append(out, lsLine(entries[0], absWorkspacePath(rel), c))
			continue
		}
		if i > 0 {
			out = append(out, "")
		}
		out = append(out, lsTree(rel, entries, c, len(rels) > 1 || c.has("R"))...)
	}
	return out, nil
}

// lsTree lists the directory rel from the entries at or below it, and the
// directories below it with -R.
func lsTree(rel string, entries []workspaceEntry, c bashCommand, header bool) []string {
	children := map[string][]workspaceEntry{}
	for _, e := range entries {
		if e.path == rel {
			continue
		}
		dir := path.Dir(e.path)
		if dir == "." {
			dir = ""
		}
		children[dir] = append(children[dir], e)
	}
	var out []string
	var walk func(dir string)
	walk = func(dir string) {
		if header {
			if len(out) > 0 {
				out = append(out, "")
			}
			out = append(out, absWorkspacePath(dir)+":")
		}
		list := children[dir]
		slices.SortFunc(list, func(a, b workspaceEntry) int { return strings.Compare(path.Base(a.path), path.Base(b.path)) })
		shown := func(e workspaceEntry) bool { return c.has("a") || !strings.HasPrefix(path.Base(e.path), ".") }
		for _, e := range list {
			if shown(e) {
				out = append(out, lsLine(e, path.Base(e.path), c))
			}
		}
		if !c.has("R") {
			return
		}
		for _, e := range list {
			if e.dir && shown(e) {
				walk(e.path)
			}
		}
	}
	walk(rel)
	return out
}

// lsLine is an entry's line: its name, with -l after type, size and change time (UTC).
func lsLine(e workspaceEntry, name string, c bashCommand) string {
	kind := "-"
	if e.dir {
		kind, name = "d", name+"/"
	}
	if !c.has("l") {
		return name
	}
	return fmt.Sprintf("%s %8d %s %s", kind, e.size, e.updated.UTC().Format("2006-01-02 15:04"), name)
}
