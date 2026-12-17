package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/auth"
	"github.com/justrag/go-backend/internal/logctx"
)

// pluginUploadBody bounds the whole multipart request: the zip plus a little
// room for the part headers and the optional name.
const pluginUploadBody = agentplugin.MaxArchive + 64<<10

var (
	errPluginUploadSize    = &agui.InputError{Status: http.StatusRequestEntityTooLarge, Code: "agent_plugin_upload_too_large"}
	errPluginInvalidUpload = &agui.InputError{Status: http.StatusUnprocessableEntity, Code: "agent_plugin_invalid_snapshot"}
)

type pluginUpload struct {
	name, filename string
	files          map[string]string
	snap           agentplugin.Snapshot
}

// AdminPluginUpload takes a zip of one skill or a plugin tree. On the
// collection it creates an upload-backed plugin; on /{id}/upload it adds a
// revision to one. The revision is a draft until an admin activates it, as
// after a Git sync. Every check runs before the first write.
func (h *AgentChatHandler) AdminPluginUpload(w http.ResponseWriter, r *http.Request) {
	if !h.agentSurfaceEnabled(w, r) {
		return
	}
	var id string
	if path := r.PathValue("id"); path != "" {
		v, err := uuid.Parse(path)
		if err != nil {
			pluginReply(w, r, 0, nil, errPluginMissing)
			return
		}
		id = v.String()
	}
	in, err := readPluginUpload(w, r, id == "")
	if err != nil {
		if errors.Is(err, agentplugin.ErrArchive) || errors.Is(err, errPluginInvalidUpload) {
			// The reason names at most a path inside the zip; the response carries only the code.
			logctx.From(r.Context()).Warn("agent plugin upload rejected", "plugin_id", id, "error", err)
			err = errPluginInvalidUpload
		}
		pluginReply(w, r, 0, nil, err)
		return
	}
	commit := agentplugin.ContentHash(in.files)
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	status := http.StatusOK
	err = pgx.BeginFunc(ctx, h.d.Store.pool, func(tx pgx.Tx) error {
		diff := map[string]any{"commit": commit, "filename": in.filename}
		var live *string
		if id == "" {
			name := in.name
			if name == "" {
				name = defaultPluginName(in.snap, in.filename)
			}
			if err := tx.QueryRow(ctx, `INSERT INTO harness_plugins(name,repository_url,branch) VALUES($1,NULL,NULL) RETURNING id::text`, name).Scan(&id); err != nil {
				return err
			}
			diff["name"] = name
			status = http.StatusCreated
		} else {
			var src *string
			var platform bool
			if err := tx.QueryRow(ctx, `SELECT repository_url,live_commit,platform_key IS NOT NULL FROM harness_plugins WHERE id=$1 FOR UPDATE`, id).Scan(&src, &live, &platform); err != nil {
				return err
			}
			if src != nil || platform {
				// A Git-backed plugin changes only through its branch, one of Atlas with a release.
				return errPluginInput
			}
		}
		// The same content is the same revision: uploading it again makes it the newest one.
		if _, err := tx.Exec(ctx, `INSERT INTO harness_plugin_snapshots(plugin_id,commit,content,repository_url) VALUES($1,$2,$3,NULL)
 ON CONFLICT(plugin_id,commit) DO UPDATE SET fetched_at=clock_timestamp()`, id, commit, in.snap); err != nil {
			return err
		}
		result := "draft"
		if live != nil && *live == commit {
			result = "unchanged"
		}
		if _, err := tx.Exec(ctx, `UPDATE harness_plugins SET newest_commit=$2,last_sync_at=clock_timestamp(),last_sync_trigger='upload',last_sync_status=$3,last_sync_error=NULL WHERE id=$1`, id, commit, result); err != nil {
			return err
		}
		diff["status"] = result
		_, err := tx.Exec(ctx, `INSERT INTO admin_audit_logs(operator_id,action,target_type,target_id,diff) VALUES ($1,'agent_plugin.upload','harness_plugin',$2,$3)`, auth.UserFromContext(ctx).ID, id, diff)
		return err
	})
	pluginReply(w, r, status, map[string]string{"id": id, "commit": commit}, err)
}

// readPluginUpload reads the bounded multipart body: one "file" part with the
// zip and, when creating, an optional "name". Nothing touches disk. The body
// must end with the closing delimiter: multipart.Reader reports a body cut
// after a part boundary as a clean end.
func readPluginUpload(w http.ResponseWriter, r *http.Request, create bool) (pluginUpload, error) {
	var in pluginUpload
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	boundary := params["boundary"]
	if err != nil || mt != "multipart/form-data" || boundary == "" {
		return in, errPluginInput
	}
	if r.ContentLength > pluginUploadBody {
		return in, errPluginUploadSize
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pluginUploadBody))
	if err != nil {
		return in, uploadReadError(err)
	}
	if !bytes.HasSuffix(bytes.TrimRight(body, " \t\r\n"), []byte("\r\n--"+boundary+"--")) {
		return in, errPluginInput
	}
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	var data []byte
	seen := map[string]bool{}
	for {
		part, err := mr.NextPart()
		// Only a bare EOF is the closing boundary; NextPart wraps EOF for a
		// truncated body, which must not reach parsing.
		if err == io.EOF { //nolint:errorlint // see above
			break
		}
		if err != nil {
			return in, uploadReadError(err)
		}
		field := part.FormName()
		if seen[field] || field != "file" && (field != "name" || !create) {
			return in, errPluginInput
		}
		seen[field] = true
		limit := int64(agentplugin.MaxArchive)
		if field == "name" {
			limit = 1 << 10
		}
		body, err := io.ReadAll(io.LimitReader(part, limit+1))
		if err != nil {
			return in, uploadReadError(err)
		}
		if int64(len(body)) > limit {
			if field == "file" {
				return in, errPluginUploadSize
			}
			return in, errPluginInput
		}
		if field == "file" {
			data = body
			in.filename = part.FileName()
		} else if in.name, err = pluginName(string(body), false); err != nil {
			return in, err
		}
	}
	if data == nil {
		return in, errPluginInput
	}
	in.files, err = agentplugin.ReadArchive(data)
	if err != nil {
		return in, err
	}
	in.snap, err = agentplugin.Parse(in.files)
	if err != nil {
		return in, errors.Join(errPluginInvalidUpload, err)
	}
	return in, nil
}

func uploadReadError(err error) error {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return errPluginUploadSize
	}
	return errPluginInput
}

// pluginName trims a display name; empty is allowed only when the caller
// falls back to a default.
func pluginName(raw string, required bool) (string, error) {
	name := strings.TrimSpace(raw)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) || required && name == "" {
		return "", errPluginInput
	}
	return name, nil
}

// defaultPluginName names an uploaded plugin after its manifest, its only
// skill, or the zip, in that order.
func defaultPluginName(s agentplugin.Snapshot, filename string) string {
	base := filename[strings.LastIndexAny(filename, `/\`)+1:]
	candidates := []string{s.Manifest.Name, "", strings.TrimSuffix(base, ".zip")}
	if len(s.Skills) == 1 && len(s.Agents) == 0 {
		candidates[1] = s.Skills[0].Name
	}
	for _, c := range candidates {
		if name, err := pluginName(c, true); err == nil {
			return name
		}
	}
	return "Plugin"
}

// gitOnlyFields are the item-update fields an uploaded plugin does not have
// (not named *Keys: internal/pipeline reads such lists as site_config keys).
var gitOnlyFields = []string{"repository_url", "branch", "credential", "sync_schedule", "auto_activate"}

// refuseGitKeys rejects an update of an uploaded plugin that names a Git-only
// field, even as null, and leaves the body for pluginPayload to decode.
// encoding/json matches keys case-insensitively, so this does too.
func refuseGitKeys(w http.ResponseWriter, r *http.Request) error {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		return errPluginInput
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil {
		return errPluginInput
	}
	for key := range keys {
		for _, git := range gitOnlyFields {
			if strings.EqualFold(key, git) {
				return errPluginInput
			}
		}
	}
	return nil
}
