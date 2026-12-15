package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"

	"github.com/justrag/go-backend/internal/fetcher"
)

// allowFileScheme gates file:// URL acceptance. False by default so production
// never allows local-file access. Tests set it true via init().
var allowFileScheme bool

// safeTransportInstalled is set to true inside installOnce.Do when a caller
// has registered an SSRF-safe transport. Used by requireSafeTransport.
var safeTransportInstalled bool

// CloneOptions configures CloneAndCollect.
type CloneOptions struct {
	URL       string
	Branch    string            // "" => default HEAD
	Token     string            // "" => public
	Transport http.RoundTripper // SSRF-safe; nil => go-git default (tests/local file://)
}

// RepoFile is a file from the cloned repo that passed the ignore rules and
// ShouldIngest.
type RepoFile struct {
	Path string
	// BlobSHA is the git blob hash of Content — the file's own blob hash
	// unless ingestion changed the content (Markdown: HTML comments
	// stripped, front matter made readable). Hashing what is stored means a
	// change to those transforms re-ingests the files they touch at the next
	// sync.
	BlobSHA  string
	Size     int
	MimeType string
	Content  []byte
}

// CloneResult holds the HEAD commit SHA and the collected files.
type CloneResult struct {
	CommitSHA string
	// HeadCommitAt is the HEAD commit's committer time — the repository's
	// content date (W4-R11). The clone is shallow (Depth: 1), so no
	// per-file history exists to derive a per-file date from; every file
	// of one sync therefore shares this single timestamp. Coarser than a
	// real per-file date, but still a CONTENT date rather than the ingest
	// timestamp, which is what the freshness surfaces need.
	//
	// The committer time (not the author time) is deliberate: a rebased or
	// cherry-picked commit keeps its original author date, sometimes years
	// old, while the committer date is when this content actually landed
	// on the branch we cloned.
	HeadCommitAt time.Time
	Files        []RepoFile
	// Truncated is true when the file list was capped at GitRepoMaxFiles.
	Truncated bool
}

var installOnce sync.Once

// InstallSafeGitTransport routes go-git's https traffic through rt. Process-wide
// (go-git's protocol registry is global); idempotent via sync.Once.
func InstallSafeGitTransport(rt http.RoundTripper) {
	if rt == nil {
		return
	}
	installOnce.Do(func() {
		c := &http.Client{Transport: rt, CheckRedirect: checkGitRedirect}
		client.InstallProtocol("https", githttp.NewClient(c))
		safeTransportInstalled = true
	})
}

// maxGitRedirects bounds the redirect hops of one git HTTP request.
const maxGitRedirects = 5

// validateTarget is the SSRF check run on a git URL before any request and on
// every redirect hop. The dial-time check in the safe transport only sees the
// address it connects to; behind an egress proxy (HTTPS_PROXY) that is the
// proxy, so the target itself has to be checked here. A var for tests.
var validateTarget = fetcher.ValidateURL

// errBlockedTarget marks a git URL (or redirect hop) refused by validateTarget.
var errBlockedTarget = errors.New("gitrepo: repository host is not allowed")

// checkTarget refuses an https git URL whose host resolves to a private,
// loopback or link-local address. file:// (tests) is exempt.
func checkTarget(ctx context.Context, rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("%w: %w", errBlockedTarget, err)
	}
	if u.Scheme == "file" {
		return nil
	}
	if err := validateTarget(ctx, rawURL); err != nil {
		return fmt.Errorf("%w: %w", errBlockedTarget, err)
	}
	return nil
}

// checkGitRedirect is the CheckRedirect of the safe git client: https only,
// a bounded number of hops, and every hop passes the SSRF check.
func checkGitRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxGitRedirects {
		return fmt.Errorf("gitrepo: stopped after %d redirects", maxGitRedirects)
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("%w: redirect to scheme %q", errBlockedTarget, req.URL.Scheme)
	}
	return checkTarget(req.Context(), req.URL.String())
}

// requireSafeTransport returns an error when an https clone would run without
// an SSRF-safe transport (fail closed). file:// (tests) is exempt.
//
// The SSRF transport's safeDialContext re-resolves the host and rejects
// loopback/RFC1918/169.254.0.0/16 on EVERY dial, including redirect hops.
// This satisfies the per-hop re-check requirement; the global install via
// InstallSafeGitTransport is acceptable because it is called once at startup
// before any user-supplied URL is processed.
func requireSafeTransport(scheme string, transportProvided, installed bool) error {
	if scheme == "https" && !transportProvided && !installed {
		return errors.New("gitrepo: refusing https clone without an SSRF-safe transport")
	}
	return nil
}

// CloneAndCollect shallow-clones the repo to a temp dir, walks the HEAD tree,
// applies the ignore rules (defaults + the repo's .atlasignore) and
// ShouldIngest, and returns the surviving files with content. HTML comments
// are stripped from Markdown files.
func CloneAndCollect(ctx context.Context, opts CloneOptions) (*CloneResult, error) {
	if opts.Transport != nil {
		InstallSafeGitTransport(opts.Transport)
	}
	if err := validateRepoURL(opts.URL); err != nil {
		return nil, err
	}

	u, _ := url.Parse(opts.URL) // already validated; ignore error
	if err := requireSafeTransport(u.Scheme, opts.Transport != nil, safeTransportInstalled); err != nil {
		return nil, err
	}
	if err := checkTarget(ctx, opts.URL); err != nil {
		return nil, err
	}

	tmp, err := os.MkdirTemp("", "gitrepo-*")
	if err != nil {
		return nil, fmt.Errorf("mkdtemp: %w", err)
	}
	defer os.RemoveAll(tmp)

	co := &git.CloneOptions{
		URL:          opts.URL,
		Depth:        1,
		SingleBranch: true,
		Tags:         git.NoTags,
	}
	if opts.Branch != "" {
		co.ReferenceName = plumbing.NewBranchReferenceName(opts.Branch)
	}
	if opts.Token != "" {
		co.Auth = &githttp.BasicAuth{Username: "git", Password: opts.Token}
	}

	repo, err := git.PlainCloneContext(ctx, tmp, false, co)
	if err != nil {
		return nil, fmt.Errorf("clone: %w", err)
	}
	head, err := repo.Head()
	if err != nil {
		return nil, fmt.Errorf("head: %w", err)
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("tree: %w", err)
	}

	ignoreContent, err := readAtlasIgnore(tree)
	if err != nil {
		return nil, err
	}
	rules := NewIgnoreRules(ignoreContent)

	var collected []RepoFile
	var truncated bool
	walkErr := tree.Files().ForEach(func(f *object.File) error {
		if len(collected) >= GitRepoMaxFiles {
			truncated = true
			return storer.ErrStop
		}
		// Reject paths that could escape the storage prefix. The storage key
		// is derived from the blob SHA (see sync.go), so attacker-controlled
		// path bytes never reach the storage layer — this is defense in depth
		// to keep traversal/absolute paths out of the DB and pipeline entirely.
		if path.IsAbs(f.Name) || strings.HasPrefix(f.Name, "/") || strings.Contains(f.Name, "..") {
			return nil
		}
		// Path/size filters first — avoid reading huge or excluded blobs into memory.
		if rules.Excluded(f.Name) {
			return nil
		}
		ok, mime := ShouldIngestPath(f.Name, int(f.Size))
		if !ok {
			return nil
		}
		content, rerr := f.Contents()
		if rerr != nil {
			return nil // skip unreadable blob, don't fail the whole sync
		}
		cb := []byte(content)
		// Binary content sniff on survivors only.
		if IsBinaryContent(cb) {
			return nil
		}
		blobSHA := f.Hash.String()
		if mime == "text/markdown" {
			// Front matter first: only a block at the top of the file as
			// written counts, never one a removed comment moved there.
			if shaped := StripHTMLComments(FormatFrontMatter(cb)); !bytes.Equal(shaped, cb) {
				cb = shaped
				blobSHA = plumbing.ComputeHash(plumbing.BlobObject, cb).String()
			}
		}
		collected = append(collected, RepoFile{
			Path:     f.Name,
			BlobSHA:  blobSHA,
			Size:     len(cb),
			MimeType: mime,
			Content:  cb,
		})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk tree: %w", walkErr)
	}
	return &CloneResult{
		CommitSHA:    head.Hash().String(),
		HeadCommitAt: commit.Committer.When,
		Files:        collected,
		Truncated:    truncated,
	}, nil
}

// readAtlasIgnore returns the content of the repo-root .atlasignore, or nil
// when the repo has none. A file over maxAtlasIgnoreBytes fails the sync
// rather than being applied in part.
func readAtlasIgnore(tree *object.Tree) ([]byte, error) {
	f, err := tree.File(AtlasIgnoreFile)
	if errors.Is(err, object.ErrFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", AtlasIgnoreFile, err)
	}
	if f.Size > maxAtlasIgnoreBytes {
		return nil, fmt.Errorf("%s is larger than %d KiB", AtlasIgnoreFile, maxAtlasIgnoreBytes>>10)
	}
	content, err := f.Contents()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", AtlasIgnoreFile, err)
	}
	return []byte(content), nil
}

// validateRepoURL enforces https always; file:// only when allowFileScheme is
// true (tests); rejects userinfo to prevent host-confusion attacks.
func validateRepoURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse repo url: %w", err)
	}
	if u.User != nil {
		return fmt.Errorf("unsupported repo url: userinfo not allowed")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "file":
		if allowFileScheme {
			return nil
		}
		return fmt.Errorf("unsupported repo url scheme %q (file:// is not allowed in production)", u.Scheme)
	default:
		return fmt.Errorf("unsupported repo url scheme %q (https only)", u.Scheme)
	}
}
