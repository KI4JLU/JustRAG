package gitrepo

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/fetcher"
)

const pluginPackLimit = 8 << 20

var errPluginLimit = errors.New("plugin repository exceeds size or object limit")

type boundedGitHTTP struct{ http.RoundTripper }
type limitedBody struct {
	io.Reader
	io.Closer
}

func (t boundedGitHTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.RoundTripper.RoundTrip(req)
	if err == nil {
		resp.Body = limitedBody{io.LimitReader(resp.Body, pluginPackLimit+1), resp.Body}
	}
	return resp, err
}

func ValidPluginBranch(branch string) bool {
	return branch != "" && len(branch) <= 128 && plumbing.NewBranchReferenceName(branch).Validate() == nil
}

// FetchPlugin reads one exact branch through smart HTTP. No worktree,
// repository configuration, filters, submodules or executable hooks are loaded.
func FetchPlugin(ctx context.Context, src, branch string) (string, map[string]string, error) {
	if !agentplugin.ValidURL(src) || !ValidPluginBranch(branch) {
		return "", nil, errors.New("invalid plugin source")
	}
	if err := checkTarget(ctx, src); err != nil {
		return "", nil, err
	}
	client := fetcher.DirectHTTPClient(0)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("plugin redirect refused") }
	client.Transport = boundedGitHTTP{client.Transport}
	return fetchPlugin(ctx, githttp.NewClient(client), src, branch)
}

func fetchPlugin(ctx context.Context, t transport.Transport, src, branch string) (string, map[string]string, error) {
	ep, err := transport.NewEndpoint(src)
	if err != nil {
		return "", nil, err
	}
	sess, err := t.NewUploadPackSession(ep, nil)
	if err != nil {
		return "", nil, err
	}
	defer sess.Close()
	refs, err := sess.AdvertisedReferencesContext(ctx)
	if err != nil {
		return "", nil, err
	}
	head, ok := refs.References[plumbing.NewBranchReferenceName(branch).String()]
	if !ok {
		return "", nil, errors.New("branch not found")
	}
	if !refs.Capabilities.Supports(capability.Shallow) {
		return "", nil, errors.New("shallow fetch unsupported")
	}
	req := packp.NewUploadPackRequest()
	if err := req.Capabilities.Set(capability.Shallow); err != nil {
		return "", nil, err
	}
	req.Depth = packp.DepthCommits(1)
	req.Wants = []plumbing.Hash{head}
	resp, err := sess.UploadPack(ctx, req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Close()
	raw, err := io.ReadAll(io.LimitReader(resp, pluginPackLimit+1))
	if err != nil {
		return "", nil, err
	}
	if err = checkPluginPack(ctx, raw); err != nil {
		return "", nil, err
	}
	store := memory.NewStorage()
	if err = packfile.UpdateObjectStorage(store, bytes.NewReader(raw)); err != nil {
		return "", nil, err
	}
	commit, err := object.GetCommit(store, head)
	if err != nil {
		return "", nil, err
	}
	tree, err := commit.Tree()
	if err != nil {
		return "", nil, err
	}
	walker := object.NewTreeWalker(tree, true, nil)
	defer walker.Close()
	files := map[string]string{}
	total := 0
	for n := 0; ; n++ {
		p, e, err := walker.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		if err = ctx.Err(); err != nil {
			return "", nil, err
		}
		if n >= 2048 {
			return "", nil, errPluginLimit
		}
		if e.Mode == filemode.Dir || !agentplugin.Relevant(p) {
			continue
		}
		if e.Mode != filemode.Regular && e.Mode != filemode.Executable {
			return "", nil, fmt.Errorf("non-regular plugin file: %q", p)
		}
		b, err := object.GetBlob(store, e.Hash)
		if err != nil {
			return "", nil, err
		}
		total += int(b.Size)
		if b.Size > agentplugin.MaxFile || total > agentplugin.MaxTotal || len(files) >= agentplugin.MaxFiles {
			return "", nil, errPluginLimit
		}
		body, err := (&object.File{Blob: *b}).Contents()
		if err != nil {
			return "", nil, err
		}
		files[p] = body
	}
	return head.String(), files, nil
}

// Bound inflated objects and delta result sizes before the pack parser can
// allocate storage for them. Delta headers encode base and result as varints.
func checkPluginPack(ctx context.Context, raw []byte) error {
	if len(raw) > pluginPackLimit {
		return errPluginLimit
	}
	scanner := packfile.NewScanner(bytes.NewReader(raw))
	defer scanner.Close()
	_, count, err := scanner.Header()
	if err != nil {
		return err
	}
	if count > 2048 {
		return errPluginLimit
	}
	var total uint64
	for range count {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := scanner.NextObjectHeader()
		if err != nil {
			return err
		}
		if h.Length < 0 || h.Length > pluginPackLimit {
			return errPluginLimit
		}
		total += uint64(h.Length)
		if h.Type == plumbing.OFSDeltaObject || h.Type == plumbing.REFDeltaObject {
			var delta bytes.Buffer
			if _, _, err = scanner.NextObject(&delta); err != nil {
				return err
			}
			if _, err = binary.ReadUvarint(&delta); err != nil {
				return err
			}
			size, err := binary.ReadUvarint(&delta)
			if err != nil || size > pluginPackLimit {
				return errPluginLimit
			}
			total += size
		} else if _, _, err = scanner.NextObject(io.Discard); err != nil {
			return err
		}
		if total > 2*pluginPackLimit {
			return errPluginLimit
		}
	}
	return nil
}
