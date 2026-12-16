package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/mcp"
)

const (
	pluginA = "11111111-1111-4111-8111-111111111111"
	pluginB = "22222222-2222-4222-8222-222222222222"
)

// testSkillSpace mounts plugin A (skills research, shared) and plugin B
// (skill shared) at /skills; revoked lists plugins that fail authorization.
// The oracle is the path layout of agentplugin_files.go: short names for a
// unique skill, /skills/<plugin UUID>/<name> always.
func testSkillSpace(t *testing.T, revoked ...string) (agentFileSpace, *[]map[string]string) {
	t.Helper()
	research := agentplugin.Skill{Name: "research", Description: "Research.", Body: "Do research.\n",
		Definition: "---\nname: research\ndescription: Research.\n---\nDo research.\n",
		Files:      map[string]string{"references/researcher.md": "line one\nline two\nNeedle three\n", "references/writer.md": "write\n", "scripts/x.py": "print(1)\n", "empty.txt": ""}}
	sharedA := agentplugin.Skill{Name: "shared", Description: "A.", Body: "A body", Files: map[string]string{"a.md": "from A\n"}}
	sharedB := agentplugin.Skill{Name: "shared", Description: "B.", Body: "B body", Files: map[string]string{"b.md": "from B needle\n"}}
	tree := buildSkillTree([]livePlugin{
		{ID: pluginA, Commit: "c1", Content: agentplugin.Snapshot{Skills: []agentplugin.Skill{research, sharedA}}},
		{ID: pluginB, Commit: "c2", Content: agentplugin.Snapshot{Skills: []agentplugin.Skill{sharedB}}},
	})
	tree.authorize = func(_ context.Context, plugin, _ string) error {
		for _, r := range revoked {
			if r == plugin {
				return errPluginRevoked
			}
		}
		return nil
	}
	var events []map[string]string
	tree.record = func(_ context.Context, d map[string]string) error {
		events = append(events, d)
		return nil
	}
	return agentFileSpace{skillsRoot: tree}, &events
}

func callFileTool(t *testing.T, run func(context.Context, json.RawMessage) (string, error), args any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	return run(context.Background(), raw)
}

func visibleMsgOf(t *testing.T, err error) string {
	t.Helper()
	var v *mcp.VisibleError
	require.True(t, errors.As(err, &v), "want a visible error, got %v", err)
	return v.Msg
}

func TestReadResolvesSkillPaths(t *testing.T) {
	cases := []struct {
		name, path, want, err string
		revoked               []string
	}{
		{name: "resource by short name", path: "/skills/research/references/researcher.md", want: skillResourceLabel + "     1\tline one\n     2\tline two\n     3\tNeedle three"},
		{name: "SKILL.md is the definition, no DATA label", path: "/skills/research/SKILL.md", want: "     1\t---\n     2\tname: research\n     3\tdescription: Research.\n     4\t---\n     5\tDo research."},
		{name: "UUID alias of a unique skill", path: "/skills/" + pluginA + "/research/references/writer.md", want: skillResourceLabel + "     1\twrite"},
		{name: "UUID alias of a shared name", path: "/skills/" + pluginB + "/shared/b.md", want: skillResourceLabel + "     1\tfrom B needle"},
		{name: "rebuilt SKILL.md of an old snapshot", path: "/skills/" + pluginA + "/shared/SKILL.md", want: "     1\t---\n     2\tname: shared\n     3\tdescription: \"A.\"\n     4\t---\n     5\tA body"},
		{name: "empty file", path: "/skills/research/empty.txt", want: skillResourceLabel + "(The file is empty.)"},
		{name: "trailing slash is the same path", path: "/skills/research/references/writer.md/", want: skillResourceLabel + "     1\twrite"},
		{name: "shared name needs the alias", path: "/skills/shared/a.md", err: `Two plugins define the skill "shared"`},
		{name: "traversal", path: "/skills/../etc/passwd", err: `".."`},
		{name: "traversal inside a skill", path: "/skills/research/../shared/a.md", err: `".."`},
		{name: "dot segment", path: "/skills/./research/SKILL.md", err: `"."`},
		{name: "double slash", path: "/skills//research/SKILL.md", err: "empty"},
		{name: "relative path", path: "skills/research/SKILL.md", err: "absolute path"},
		{name: "empty path", path: "", err: "A path is required"},
		{name: "backslash", path: `/skills/research\SKILL.md`, err: "Invalid path"},
		{name: "other root", path: "/etc/passwd", err: "Readable directories: /skills"},
		{name: "missing file", path: "/skills/research/references/nope.md", err: "No file or directory at that path."},
		{name: "unknown skill", path: "/skills/nope/SKILL.md", err: "No file or directory"},
		{name: "unknown skill under a plugin", path: "/skills/" + pluginB + "/research/SKILL.md", err: "No file or directory"},
		{name: "prefix of a file name is no directory", path: "/skills/research/refer", err: "No file or directory"},
		{name: "directory", path: "/skills/research/references", err: "is a directory"},
		{name: "root", path: "/", err: "is a directory"},
		{name: "unavailable plugin", path: "/skills/research/SKILL.md", revoked: []string{pluginA}, err: errPluginRevoked.Msg},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			space, events := testSkillSpace(t, tc.revoked...)
			got, err := callFileTool(t, space.read, map[string]any{"file_path": tc.path})
			if tc.err != "" {
				require.Contains(t, visibleMsgOf(t, err), tc.err)
				require.Empty(t, *events, "a refused read records nothing")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			require.Len(t, *events, 1)
		})
	}
}

func TestReadAuditsLikeLoadSkill(t *testing.T) {
	space, events := testSkillSpace(t)
	_, err := callFileTool(t, space.read, map[string]any{"file_path": "/skills/" + pluginB + "/shared/SKILL.md"})
	require.NoError(t, err)
	// A non-empty resource keeps the read out of the skill steps (answerStepsSQL).
	require.Equal(t, []map[string]string{{"plugin_id": pluginB, "commit": "c2", "skill": "shared", "resource": "SKILL.md"}}, *events)
}

func TestReadOffsetAndLimit(t *testing.T) {
	var body strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&body, "row %d\n", i)
	}
	long := strings.Repeat("x", 3000)
	space := agentFileSpace{"t": staticTree{"/t/f": body.String(), "/t/long": long + "\nend", "/t/big": strings.Repeat(strings.Repeat("y", 200)+"\n", 400)}}
	cases := []struct {
		name   string
		args   map[string]any
		want   string
		err    string
		suffix string
	}{
		{name: "window", args: map[string]any{"offset": 5, "limit": 2}, want: "     5\trow 5\n     6\trow 6\n[Lines 5–6 of 30. Read on with offset=7.]"},
		{name: "to the end", args: map[string]any{"offset": 29}, want: "    29\trow 29\n    30\trow 30\n[Lines 29–30 of 30.]"},
		{name: "offset 0 reads from the start", args: map[string]any{"offset": 0, "limit": 1}, want: "     1\trow 1\n[Lines 1–1 of 30. Read on with offset=2.]"},
		{name: "past the end", args: map[string]any{"offset": 31}, err: "past its end"},
		{name: "limit too large", args: map[string]any{"limit": 2001}, err: "between 1 and 2000"},
		{name: "limit zero", args: map[string]any{"limit": 0}, err: "between 1 and 2000"},
		{name: "unknown parameter", args: map[string]any{"pages": "1"}, err: `Read does not support the parameter "pages". Supported: file_path, offset, limit.`},
		{name: "the bridge's scope ids are no parameters", args: map[string]any{"limit": 1, "chat_id": "c", "KB_ID": "k"}, want: "     1\trow 1\n[Lines 1–1 of 30. Read on with offset=2.]"},
		{name: "wrong type", args: map[string]any{"offset": "x"}, err: "Invalid Read arguments"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.args["file_path"] = "/t/f"
			got, err := callFileTool(t, space.read, tc.args)
			if tc.err != "" {
				require.Contains(t, visibleMsgOf(t, err), tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
	t.Run("long line is cut", func(t *testing.T) {
		got, err := callFileTool(t, space.read, map[string]any{"file_path": "/t/long"})
		require.NoError(t, err)
		require.Equal(t, "     1\t"+strings.Repeat("x", readMaxLineRunes)+"…\n     2\tend", got)
	})
	t.Run("output fits the budget and says where to read on", func(t *testing.T) {
		got, err := callFileTool(t, space.read, map[string]any{"file_path": "/t/big"})
		require.NoError(t, err)
		require.LessOrEqual(t, jsonLen(got), fileToolBudget)
		require.Regexp(t, `\n\[Lines 1–\d+ of 400\. Read on with offset=\d+\.\]$`, got)
		out := boundedToolOutput(readToolName, map[string]any{"result": got})
		require.Equal(t, got, out["result"], "the generic cap leaves it whole")
	})
}

// staticTree is a tree of fixed files for the tool format tests.
type staticTree map[string]string

func (s staticTree) files(_ context.Context, dir string) ([]agentFile, error) {
	var out []agentFile
	for p, c := range s {
		if p == dir || strings.HasPrefix(p, dir+"/") {
			out = append(out, agentFile{path: p, content: c})
		}
	}
	if len(out) == 0 {
		return nil, errFileNotFound(dir)
	}
	sortFiles(out)
	return out, nil
}

func sortFiles(f []agentFile) {
	for i := range f {
		for j := i + 1; j < len(f); j++ {
			if f[j].path < f[i].path {
				f[i], f[j] = f[j], f[i]
			}
		}
	}
}

func TestGlob(t *testing.T) {
	cases := []struct {
		name    string
		args    map[string]any
		want    string
		err     string
		revoked []string
	}{
		{name: "all markdown", args: map[string]any{"pattern": "**/*.md"}, want: strings.Join([]string{
			"/skills/" + pluginA + "/shared/SKILL.md", "/skills/" + pluginA + "/shared/a.md",
			"/skills/" + pluginB + "/shared/SKILL.md", "/skills/" + pluginB + "/shared/b.md",
			"/skills/research/SKILL.md", "/skills/research/references/researcher.md", "/skills/research/references/writer.md"}, "\n")},
		{name: "relative to a skill", args: map[string]any{"pattern": "references/*", "path": "/skills/research"}, want: "/skills/research/references/researcher.md\n/skills/research/references/writer.md"},
		{name: "top level only without **", args: map[string]any{"pattern": "*.md", "path": "/skills/research"}, want: "/skills/research/SKILL.md"},
		{name: "braces", args: map[string]any{"pattern": "**/*.{py,txt}", "path": "/skills/research"}, want: "/skills/research/empty.txt\n/skills/research/scripts/x.py"},
		{name: "absolute pattern", args: map[string]any{"pattern": "/skills/research/scripts/*.py"}, want: "/skills/research/scripts/x.py"},
		{name: "plugin directory lists alias paths", args: map[string]any{"pattern": "**", "path": "/skills/" + pluginB}, want: "/skills/" + pluginB + "/shared/SKILL.md\n/skills/" + pluginB + "/shared/b.md"},
		{name: "absolute alias pattern of a unique skill", args: map[string]any{"pattern": "/skills/" + pluginA + "/research/*.md"}, want: "/skills/" + pluginA + "/research/SKILL.md"},
		{name: "absolute pattern under another root", args: map[string]any{"pattern": "/etc/*"}, err: "Readable directories: /skills"},
		{name: "traversal in the pattern", args: map[string]any{"pattern": "../etc/*", "path": "/skills"}, err: `".."`},
		{name: "unique skill by alias keeps the alias", args: map[string]any{"pattern": "*.md", "path": "/skills/" + pluginA + "/research"}, want: "/skills/" + pluginA + "/research/SKILL.md"},
		{name: "no match", args: map[string]any{"pattern": "*.pdf"}, want: "No files found."},
		{name: "revoked plugin is left out of the tree", args: map[string]any{"pattern": "**/SKILL.md"}, revoked: []string{pluginA}, want: "/skills/" + pluginB + "/shared/SKILL.md"},
		{name: "revoked plugin named directly", args: map[string]any{"pattern": "*", "path": "/skills/research"}, revoked: []string{pluginA}, err: errPluginRevoked.Msg},
		{name: "bad pattern", args: map[string]any{"pattern": "[a"}, err: "Invalid glob pattern"},
		{name: "nested braces", args: map[string]any{"pattern": "{a,{b,c}}"}, err: "Invalid glob pattern"},
		{name: "empty pattern", args: map[string]any{"pattern": ""}, err: "Invalid glob pattern"},
		{name: "traversal in path", args: map[string]any{"pattern": "*", "path": "/skills/.."}, err: `".."`},
		{name: "a file is no directory", args: map[string]any{"pattern": "/skills/research/SKILL.md/*"}, want: "No files found."},
		{name: "unknown parameter", args: map[string]any{"pattern": "*", "type": "md"}, err: `Glob does not support the parameter "type"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			space, _ := testSkillSpace(t, tc.revoked...)
			got, err := callFileTool(t, space.glob, tc.args)
			if tc.err != "" {
				require.Contains(t, visibleMsgOf(t, err), tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
	t.Run("result cap", func(t *testing.T) {
		files := staticTree{}
		for i := range 150 {
			files[fmt.Sprintf("/t/%03d.md", i)] = ""
		}
		got, err := callFileTool(t, agentFileSpace{"t": files}.glob, map[string]any{"pattern": "*.md", "path": "/t"})
		require.NoError(t, err)
		require.True(t, strings.HasSuffix(got, "\n[100 of 150 files shown. Use a more specific path or pattern.]"))
	})
}

func TestGrepModes(t *testing.T) {
	text := "alpha\nbeta needle\ngamma\ndelta\nepsilon\nzeta needle\neta\n"
	space := agentFileSpace{"t": staticTree{"/t/a.md": text, "/t/b.txt": "NEEDLE\n", "/t/sub/c.md": "none\n"}}
	cases := []struct {
		name string
		args map[string]any
		want string
		err  string
	}{
		{name: "files by default", args: map[string]any{"pattern": "needle"}, want: "Found 1 files\n/t/a.md"},
		{name: "case-insensitive", args: map[string]any{"pattern": "needle", "-i": true}, want: "Found 2 files\n/t/a.md\n/t/b.txt"},
		{name: "count", args: map[string]any{"pattern": "needle", "-i": true, "output_mode": "count"}, want: "/t/a.md:2\n/t/b.txt:1"},
		{name: "content with numbers", args: map[string]any{"pattern": "needle", "output_mode": "content"}, want: "/t/a.md:2:beta needle\n/t/a.md:6:zeta needle"},
		{name: "content without numbers", args: map[string]any{"pattern": "needle", "output_mode": "content", "-n": false}, want: "/t/a.md:beta needle\n/t/a.md:zeta needle"},
		{name: "context groups", args: map[string]any{"pattern": "needle", "output_mode": "content", "-C": 1}, want: "/t/a.md-1-alpha\n/t/a.md:2:beta needle\n/t/a.md-3-gamma\n--\n/t/a.md-5-epsilon\n/t/a.md:6:zeta needle\n/t/a.md-7-eta"},
		{name: "merged context", args: map[string]any{"pattern": "needle", "output_mode": "content", "-A": 3}, want: "/t/a.md:2:beta needle\n/t/a.md-3-gamma\n/t/a.md-4-delta\n/t/a.md-5-epsilon\n/t/a.md:6:zeta needle\n/t/a.md-7-eta"},
		{name: "before overrides -C", args: map[string]any{"pattern": "zeta", "output_mode": "content", "-C": 2, "-B": 0}, want: "/t/a.md:6:zeta needle\n/t/a.md-7-eta"},
		{name: "glob by name", args: map[string]any{"pattern": "e", "glob": "*.md"}, want: "Found 2 files\n/t/a.md\n/t/sub/c.md"},
		{name: "glob by path", args: map[string]any{"pattern": "e", "glob": "sub/**", "path": "/t"}, want: "Found 1 files\n/t/sub/c.md"},
		{name: "one file as path", args: map[string]any{"pattern": "a$", "path": "/t/a.md", "output_mode": "count"}, want: "/t/a.md:4"},
		{name: "head limit", args: map[string]any{"pattern": "a", "output_mode": "content", "head_limit": 2}, want: "/t/a.md:1:alpha\n/t/a.md:2:beta needle\n[Result lines 1–2 of 6. Continue with offset=2.]"},
		{name: "offset", args: map[string]any{"pattern": "a", "output_mode": "content", "offset": 5}, want: "/t/a.md:7:eta\n[Result lines 6–6 of 6.]"},
		{name: "no match", args: map[string]any{"pattern": "omega"}, want: "No matches found."},
		{name: "no match count", args: map[string]any{"pattern": "omega", "output_mode": "count"}, want: "0 matches."},
		{name: "RE2 only", args: map[string]any{"pattern": `(?<=a)b`}, err: "Invalid regular expression (Go RE2 syntax): invalid named capture."},
		{name: "counted repetition too large", args: map[string]any{"pattern": strings.Repeat("a{1000}", 25)}, err: "too complex"},
		{name: "unknown mode", args: map[string]any{"pattern": "a", "output_mode": "lines"}, err: "output_mode is"},
		{name: "unsupported flag", args: map[string]any{"pattern": "a", "multiline": true}, err: `Grep does not support the parameter "multiline". Supported: pattern, path, glob`},
		{name: "context too large", args: map[string]any{"pattern": "a", "-C": 50}, err: "-A, -B and -C take 0 to 20 lines"},
		{name: "offset past the end", args: map[string]any{"pattern": "needle", "offset": 5}, err: "past the 1 result lines"},
		{name: "empty pattern", args: map[string]any{"pattern": ""}, err: "pattern"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := callFileTool(t, space.grep, tc.args)
			if tc.err != "" {
				require.Contains(t, visibleMsgOf(t, err), tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestGrepAcrossSkills(t *testing.T) {
	space, events := testSkillSpace(t)
	got, err := callFileTool(t, space.grep, map[string]any{"pattern": "needle", "-i": true, "path": "/skills"})
	require.NoError(t, err)
	require.Equal(t, "Found 2 files\n/skills/"+pluginB+"/shared/b.md\n/skills/research/references/researcher.md", got)
	require.Empty(t, *events, "searching records no skill load")
	_, err = callFileTool(t, space.grep, map[string]any{"pattern": "x", "path": "/skills/shared"})
	require.Contains(t, visibleMsgOf(t, err), "Two plugins define")
}

func TestFileToolsAtLevels(t *testing.T) {
	space, _ := testSkillSpace(t)
	tools := agentFileTools(space, func(name string) ToolLevel {
		if name == globToolName {
			return ToolBlock
		}
		return ToolAllow
	})
	var names []string
	for _, tl := range tools {
		names = append(names, tl.Name())
	}
	require.Equal(t, []string{readToolName, grepToolName}, names)
}

func TestSkillCatalogNamesBaseDirectories(t *testing.T) {
	p := &pluginTurn{}
	plugins := []livePlugin{
		{ID: pluginA, Commit: "c1", Content: agentplugin.Snapshot{Skills: []agentplugin.Skill{{Name: "research", Description: "R."}, {Name: "shared", Description: "A."}}}},
		{ID: pluginB, Commit: "c2", Content: agentplugin.Snapshot{Skills: []agentplugin.Skill{{Name: "shared", Description: "B."}}}},
	}
	list, catalog, _ := p.skills("atlas", plugins, ToolAllow.approval(), true)
	require.Contains(t, list, `/research — "R." — base directory /skills/research`)
	require.Contains(t, list, `/`+pluginB+`/shared — "B." — base directory /skills/`+pluginB+`/shared`)
	require.Equal(t, "/skills/"+pluginA+"/shared", catalog[pluginA+"/shared"].mount)
	// The catalog's base directory is the tree's mount.
	require.Equal(t, catalog["research"].mount, buildSkillTree(plugins).skillMount(catalog["research"]))
	require.Equal(t, catalog[pluginB+"/shared"].mount, buildSkillTree(plugins).skillMount(catalog[pluginB+"/shared"]))
	list, catalog, _ = p.skills("atlas", plugins, ToolAllow.approval(), false)
	require.NotContains(t, list, "base directory")
	require.Empty(t, catalog["research"].mount)
	require.NotContains(t, skillCatalogPrefix(true, nil), "Read")
	space, _ := testSkillSpace(t)
	globOnly := agentFileTools(space, func(name string) ToolLevel {
		if name == globToolName {
			return ToolAllow
		}
		return ToolBlock
	})
	prefix := skillCatalogPrefix(false, globOnly)
	require.NotContains(t, prefix, "load_skill")
	require.Contains(t, prefix, "use Glob on them")
	require.NotContains(t, prefix, "Read")
	require.Contains(t, prefix, "frontmatter, file names and the content of every other file")
}

// Oracle: the bounds themselves — no overflow, no panic, a bounded result
// and a bounded run time on adversarial input.
func TestFileToolsAdversarialInput(t *testing.T) {
	many := strings.Repeat("x\n", 200_000)
	space := agentFileSpace{"t": staticTree{"/t/a": many, "/t/b": many}}
	t.Run("huge head_limit with an offset", func(t *testing.T) {
		got, err := callFileTool(t, space.grep, map[string]any{"pattern": "x", "output_mode": "content", "head_limit": math.MaxInt, "offset": 1000})
		require.NoError(t, err)
		require.LessOrEqual(t, jsonLen(got), fileToolBudget)
		require.Regexp(t, `\n\[Result lines 1001–\d+ of 400000\. Continue with offset=\d+\.\]$`, got)
	})
	t.Run("one match per line keeps only the page", func(t *testing.T) {
		got, err := callFileTool(t, space.grep, map[string]any{"pattern": "x", "output_mode": "content", "head_limit": 1})
		require.NoError(t, err)
		require.Equal(t, "/t/a:1:x\n[Result lines 1–1 of 400000. Continue with offset=1.]", got)
	})
	t.Run("a line larger than the budget is cut, not dropped", func(t *testing.T) {
		long := agentFileSpace{"t": staticTree{"/t/l": strings.Repeat("<", 20000)}}
		got, err := callFileTool(t, long.grep, map[string]any{"pattern": "<", "output_mode": "content"})
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(got, "/t/l:1:<"))
		require.LessOrEqual(t, jsonLen(got), fileToolBudget)
	})
	t.Run("nested ** patterns stay polynomial", func(t *testing.T) {
		deep := strings.Repeat("d/", 60) + "file.txt"
		match, err := compileGlob("**/a/**/b/**/c/**/*.md")
		require.NoError(t, err)
		start := time.Now()
		require.False(t, match(deep))
		require.Less(t, time.Since(start), time.Second)
	})
	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := space.grep(ctx, json.RawMessage(`{"pattern":"x"}`))
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestGlobMatcher(t *testing.T) {
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"**", "a/b/c", true}, {"**/*.md", "x.md", true}, {"**/*.md", "a/b/x.md", true}, {"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true}, {"a/**/b", "a/x/y/c", false}, {"*.md", "a/x.md", false}, {"a/*", "a/b/c", false},
		{"{a,b}/*.py", "b/x.py", true}, {"[ab]?.txt", "bz.txt", true}, {"**/c", "c", true},
	}
	for _, tc := range cases {
		match, err := compileGlob(tc.pattern)
		require.NoError(t, err)
		require.Equal(t, tc.want, match(tc.name), "%s ~ %s", tc.pattern, tc.name)
	}
}

// Oracle: the delegation contract (agent-plugins.md): a sub-agent without a
// tools list reads its own plugin's skills with load_skill, Read, Glob and
// Grep; [] gives none; a listed tool blocked for Atlas is left out; a file
// tool at ask makes the delegation ask on every call.
func TestSubagentFileTools(t *testing.T) {
	agentsA := []agentplugin.Agent{{Name: "helper"}, {Name: "none", Tools: []string{}}, {Name: "finder", Tools: []string{"Glob", "Read"}}}
	plugins := []livePlugin{
		{ID: pluginA, Commit: "c1", Content: agentplugin.Snapshot{Agents: agentsA, Skills: []agentplugin.Skill{{Name: "research", Description: "R."}}}},
		{ID: pluginB, Commit: "c2", Content: agentplugin.Snapshot{Agents: []agentplugin.Agent{{Name: "nosk"}}}},
	}
	build := func(levels map[string]ToolLevel) map[string]*delegateTool {
		t.Helper()
		def := AgentDefinitions()[0]
		def.ToolLevels = levels
		props := agentChatProps{plugins: &pluginTurn{plugins: plugins}, agent: &def, steps: &agentSteps{}}
		tools, err := (&AgentChatHandler{}).addPluginTools(context.Background(), &props, adkbridge.NewModel(&agentFakeClient{}, "model"), nil)
		require.NoError(t, err)
		out := map[string]*delegateTool{}
		var top []string
		for _, tl := range tools {
			if d, ok := tl.(*delegateTool); ok {
				out[d.name] = d
			} else {
				top = append(top, tl.Name())
			}
		}
		for _, name := range []string{readToolName, globToolName, grepToolName} {
			require.Equal(t, levels[name] != ToolBlock, slices.Contains(top, name), name)
		}
		require.Contains(t, props.fileInstruction, "base directory /skills/research")
		return out
	}
	got := build(nil)
	require.Equal(t, []string{readToolName, globToolName, grepToolName, "load_skill"}, got["helper"].tools)
	require.Empty(t, got["none"].tools)
	require.Equal(t, []string{readToolName, globToolName}, got["finder"].tools)
	// A plugin without skills offers its sub-agent no skill tools at all.
	require.Empty(t, got["nosk"].tools)
	require.Equal(t, adkbridge.ApprovalNever, got["helper"].approval)

	got = build(map[string]ToolLevel{readToolName: ToolBlock, globToolName: ToolAsk})
	require.Equal(t, []string{globToolName, grepToolName, "load_skill"}, got["helper"].tools)
	require.Equal(t, []string{globToolName}, got["finder"].tools)
	require.Equal(t, adkbridge.ApprovalEach, got["finder"].approval)
	require.True(t, strings.HasSuffix(got["finder"].grantKey, ":each"))
}

// Errors never repeat the model's path or pattern: a reader without
// seeCitations gets a call's error but not its arguments.
func TestFileToolErrorsNameNoArguments(t *testing.T) {
	space, _ := testSkillSpace(t)
	secret := "Geheimbericht-2026.pdf"
	for _, c := range []struct {
		run  func(context.Context, json.RawMessage) (string, error)
		args map[string]any
	}{
		{space.read, map[string]any{"file_path": "/skills/research/" + secret}},
		{space.read, map[string]any{"file_path": "/" + secret}},
		{space.read, map[string]any{"file_path": "/skills/research/references"}},
		{space.glob, map[string]any{"pattern": "*", "path": "/skills/" + secret}},
		{space.grep, map[string]any{"pattern": "(" + secret}},
	} {
		_, err := callFileTool(t, c.run, c.args)
		require.NotContains(t, visibleMsgOf(t, err), "Geheim")
	}
}

func TestSkillTreeSortsWholePaths(t *testing.T) {
	tree := buildSkillTree([]livePlugin{{ID: pluginA, Commit: "c", Content: agentplugin.Snapshot{Skills: []agentplugin.Skill{
		{Name: "foo-bar", Description: "x", Body: "b"}, {Name: "foo", Description: "x", Body: "b", Files: map[string]string{"z.md": ""}}}}}})
	tree.authorize = func(context.Context, string, string) error { return nil }
	files, err := tree.files(context.Background(), "/skills")
	require.NoError(t, err)
	var paths []string
	for _, f := range files {
		paths = append(paths, f.path)
	}
	require.Equal(t, []string{"/skills/foo-bar/SKILL.md", "/skills/foo/SKILL.md", "/skills/foo/z.md"}, paths)
}
