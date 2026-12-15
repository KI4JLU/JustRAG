package gitrepo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/plumbing"
)

func TestIgnoreRules(t *testing.T) {
	const faqIgnore = "# maintainer files\r\nPRUEFBERICHT.md\nintern/\n\n  \n!README.md\n/scripts/\n"
	cases := []struct {
		name        string
		atlasignore string
		path        string
		want        bool // excluded
	}{
		// Defaults.
		{"readme at root", "", "README.md", true},
		{"readme any case", "", "Readme.txt", true},
		{"readme without extension", "", "README", true},
		{"readme in a folder", "", "docs/README.md", true},
		{"changelog", "", "CHANGELOG.md", true},
		{"license", "", "LICENSE", true},
		{"contributing", "", "CONTRIBUTING.md", true},
		{"gitlab ci", "", ".gitlab-ci.yml", true},
		{"github dir", "", ".github/workflows/ci.yml", true},
		{"dot dir in a folder", "", "docs/.drafts/a.md", true},
		{"atlasignore itself", "", ".atlasignore", true},
		{"article", "", "docs/a.md", false},
		{"readme with a language", "", "README.de.md", true},
		{"readme with a language suffix", "", "README_en.md", true},
		{"license variant", "", "LICENSE-MIT.txt", true},
		{"contributing folder", "", "docs/contributing/setup.md", false},
		{"changelog folder", "", "changelog/2026.md", false},
		{"licenses folder", "", "licenses/software.md", false},
		{"name starting with license", "", "src/license_check.go", false},
		{"folder with a dotted default name", "", "readme.d/a.md", false},
		{"readme in a contributing folder", "", "contributing/README.md", true},
		{"name containing readme", "", "docs/how-to-readme.md", false},

		// .atlasignore adds to the defaults.
		{"plain name", faqIgnore, "PRUEFBERICHT.md", true},
		{"plain name at depth", faqIgnore, "x/PRUEFBERICHT.md", true},
		{"dir pattern", faqIgnore, "intern/notes.md", true},
		{"dir pattern nested", faqIgnore, "a/intern/b/notes.md", true},
		{"dir pattern does not match a file", faqIgnore, "docs/intern", false},
		{"anchored dir", faqIgnore, "scripts/run.sh", true},
		{"anchored dir only at root", faqIgnore, "docs/scripts/run.sh", false},
		{"re-included readme", faqIgnore, "README.md", false},
		{"other defaults stay", faqIgnore, "CHANGELOG.md", true},
		{"unmatched article", faqIgnore, "studium/einschreibung.md", false},
		{"glob", "docs/*.tmp.md\n", "docs/a.tmp.md", true},
		{"double star", "**/drafts/\n", "a/b/drafts/c.md", true},
		{"cannot re-include atlasignore", "!.atlasignore\n", ".atlasignore", true},
		{"re-include a dot dir file", "!.github/\n", ".github/guide.md", false},
		{"no re-include inside an excluded dir", "intern/\n!README.md\n", "intern/README.md", true},
		{"re-include beside an excluded dir", "intern/\n!README.md\n", "README.md", false},
		{"negated class", "[!r]*.md\n", "draft.md", true},
		{"negated class keeps the excluded letter", "[!r]*.md\n", "release.md", false},
		{"double star repeats a segment", "**/a/private.md\n", "a/b/a/private.md", true},
		{"trailing double star", "docs/**\n", "docs/x/y.md", true},
		{"star does not cross a slash", "docs/*.md\n", "docs/x/y.md", false},
		{"question mark", "faq-?.md\n", "x/faq-1.md", true},
		{"escaped hash", "\\#notes.md\n", "#notes.md", true},
		{"comment line ignored", "#docs/a.md\n", "docs/a.md", false},
		{"file pattern also excludes a dir", "drafts\n", "drafts/a.md", true},
		{"posix class", "[[:digit:]]*.md\n", "2-draft.md", true},
		{"posix class no match", "[[:digit:]]*.md\n", "draft.md", false},
		{"escaped hyphen in a class is literal", "file[a\\-z].md\n", "file-.md", true},
		{"escaped hyphen in a class is no range", "file[a\\-z].md\n", "filem.md", false},
		{"bom skipped", "\xEF\xBB\xBFintern/\n", "intern/notes.md", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var content []byte
			if c.atlasignore != "" {
				content = []byte(c.atlasignore)
			}
			if got := NewIgnoreRules(content).Excluded(c.path); got != c.want {
				t.Fatalf("Excluded(%q) = %v, want %v", c.path, got, c.want)
			}
		})
	}
}

// gitFixture is a throwaway repository a test commits files to and clones.
type gitFixture struct {
	t   *testing.T
	dir string
}

func newGitFixture(t *testing.T) *gitFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available for fixture creation")
	}
	g := &gitFixture{t: t, dir: t.TempDir()}
	g.run("init", "-q")
	return g
}

func (g *gitFixture) run(args ...string) {
	g.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		g.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// commit writes files (path → content) and commits everything.
func (g *gitFixture) commit(files map[string]string) {
	g.t.Helper()
	for rel, body := range files {
		full := filepath.Join(g.dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			g.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			g.t.Fatal(err)
		}
	}
	g.run("add", "-A")
	g.run("commit", "-q", "-m", "c")
}

func (g *gitFixture) url() string { return "file://" + g.dir }

func collectedPaths(files []RepoFile) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}

// Acceptance: a repo with README.md, .gitlab-ci.yml and docs/a.md ingests
// only docs/a.md; .atlasignore keeps intern/ and PRUEFBERICHT.md out and
// `!README.md` brings the README back.
func TestCloneAndCollectAppliesIgnoreRules(t *testing.T) {
	g := newGitFixture(t)
	g.commit(map[string]string{
		"README.md":      "# repo",
		".gitlab-ci.yml": "stages: []",
		"docs/a.md":      "# a",
	})
	res, err := CloneAndCollect(context.Background(), CloneOptions{URL: g.url()})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(collectedPaths(res.Files), ","); got != "docs/a.md" {
		t.Fatalf("defaults: collected %q, want only docs/a.md", got)
	}

	g.commit(map[string]string{
		".atlasignore":      "intern/\nPRUEFBERICHT.md\n!README.md\n",
		"intern/notes.md":   "# notes",
		"PRUEFBERICHT.md":   "# report",
		"studium/faq-1.md":  "# faq",
		"CONTRIBUTING.md":   "# contributing",
		".github/issues.md": "# template",
	})
	res, err = CloneAndCollect(context.Background(), CloneOptions{URL: g.url()})
	if err != nil {
		t.Fatal(err)
	}
	want := "README.md,docs/a.md,studium/faq-1.md"
	if got := strings.Join(collectedPaths(res.Files), ","); got != want {
		t.Fatalf("with .atlasignore: collected %q, want %q", got, want)
	}
}

func TestCloneAndCollectRejectsOversizedAtlasIgnore(t *testing.T) {
	g := newGitFixture(t)
	g.commit(map[string]string{
		".atlasignore": strings.Repeat("x\n", maxAtlasIgnoreBytes/2+1),
		"docs/a.md":    "# a",
	})
	if _, err := CloneAndCollect(context.Background(), CloneOptions{URL: g.url()}); err == nil {
		t.Fatal("expected an error for an oversized .atlasignore")
	}
}

// Acceptance: an article's HTML comments never reach the stored content; its
// BlobSHA is the hash of what is stored, so files ingested before stripping
// existed are re-ingested once. A file without comments keeps its git blob.
func TestCloneAndCollectStripsMarkdownComments(t *testing.T) {
	g := newGitFixture(t)
	article := "---\ntitle: Einschreibung\n---\n# Einschreibung\n<!-- OFFEN: Frist prüfen -->\nText.\n"
	g.commit(map[string]string{
		"studium/einschreibung.md": article,
		"studium/clean.md":         "# clean\n",
		"web/page.html":            "<p>x</p><!-- kept: html is not markdown -->",
	})
	res, err := CloneAndCollect(context.Background(), CloneOptions{URL: g.url()})
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]RepoFile{}
	for _, f := range res.Files {
		byPath[f.Path] = f
	}

	a := byPath["studium/einschreibung.md"]
	// The front matter's title repeats the heading, so FormatFrontMatter
	// drops it; the comment is gone.
	wantContent := "# Einschreibung\nText.\n"
	if string(a.Content) != wantContent {
		t.Fatalf("content = %q, want %q", a.Content, wantContent)
	}
	if a.Size != len(wantContent) {
		t.Fatalf("size = %d, want %d", a.Size, len(wantContent))
	}
	if want := plumbing.ComputeHash(plumbing.BlobObject, []byte(wantContent)).String(); a.BlobSHA != want {
		t.Fatalf("BlobSHA = %s, want the hash of the stripped content %s", a.BlobSHA, want)
	}
	if raw := plumbing.ComputeHash(plumbing.BlobObject, []byte(article)).String(); a.BlobSHA == raw {
		t.Fatal("BlobSHA is the raw blob's hash; a previously ingested copy would never be replaced")
	}

	c := byPath["studium/clean.md"]
	if want := plumbing.ComputeHash(plumbing.BlobObject, []byte("# clean\n")).String(); c.BlobSHA != want {
		t.Fatalf("clean BlobSHA = %s, want the git blob %s", c.BlobSHA, want)
	}
	if !strings.Contains(string(byPath["web/page.html"].Content), "<!--") {
		t.Fatal("HTML file was stripped; only Markdown is")
	}
}

// deleteRecordingStore records which file rows a sync deletes.
type deleteRecordingStore struct {
	recordingFileStore
	deleted []string
}

func (s *deleteRecordingStore) DeleteGitRepoFileByID(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}

// Acceptance: adding a pattern to .atlasignore removes matching files that
// are already ingested at the next sync — and a change of the rules alone
// (same HEAD) does too, rather than waiting for the next commit.
func TestSyncRemovesNewlyExcludedFiles(t *testing.T) {
	g := newGitFixture(t)
	// intern/notes.md and README.md are still in the repo: only the rules
	// keep them out, so their deletion proves the rules reach the sync.
	g.commit(map[string]string{
		".atlasignore":    "intern/\n",
		"docs/a.md":       "# a\n",
		"intern/notes.md": "# notes\n",
		"README.md":       "# repo\n",
	})
	res, err := CloneAndCollect(context.Background(), CloneOptions{URL: g.url()})
	if err != nil {
		t.Fatal(err)
	}
	head := res.CommitSHA
	aSHA := res.Files[0].BlobSHA

	store := &deleteRecordingStore{}
	store.getByID = &GitRepoSourceRow{
		ID: "src-1", KbID: "kb-1", RepoURL: g.url(), Status: "active", LastCommitSHA: &head,
	}
	store.filesForSource = []GitRepoFileRow{
		{FileID: "keep", Path: "docs/a.md", BlobSHA: aSHA},
		// Ingested before: under the new rules intern/ and README.md are out.
		{FileID: "intern", Path: "intern/notes.md", BlobSHA: "x"},
		{FileID: "readme", Path: "README.md", BlobSHA: "y"},
	}
	if err := syncGitRepoSource(context.Background(), SyncDeps{
		Store: store, AsynqClient: unreachableAsynqClient(t), Storage: nopStorage{},
	}, "src-1"); err != nil {
		t.Fatal(err)
	}
	sort.Strings(store.deleted)
	if got := strings.Join(store.deleted, ","); got != "intern,readme" {
		t.Fatalf("deleted %q, want intern,readme", got)
	}
	if len(store.created) != 0 {
		t.Fatalf("created %d files, want none", len(store.created))
	}
}
