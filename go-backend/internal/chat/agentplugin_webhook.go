package chat

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/jobs"
	"github.com/justrag/go-backend/internal/logctx"
)

func validPluginPush(h http.Header, body []byte, secret, branch string) bool {
	var event struct {
		Ref     string `json:"ref"`
		Deleted bool   `json:"deleted"`
		After   string `json:"after"`
	}
	if json.Unmarshal(body, &event) != nil || event.Ref != "refs/heads/"+branch || event.Deleted || event.After == "0000000000000000000000000000000000000000" {
		return false
	}
	if h.Get("X-Gitlab-Event") == "Push Hook" && h.Get("X-Github-Event") == "" {
		got, want := sha256.Sum256([]byte(h.Get("X-Gitlab-Token"))), sha256.Sum256([]byte(secret))
		return hmac.Equal(got[:], want[:])
	}
	if h.Get("X-Github-Event") != "push" || h.Get("X-Gitlab-Event") != "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal([]byte(h.Get("X-Hub-Signature-256")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}

// PluginWebhook acknowledges all deliveries uniformly. The queued generation
// becomes invalid when the admin disables, moves or rotates the webhook.
func (h *AgentChatHandler) PluginWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	defer w.WriteHeader(http.StatusAccepted)
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		return
	}
	var encrypted, branch, version string
	err = h.d.Store.pool.QueryRow(ctx, `SELECT webhook_secret,branch,webhook_version::text FROM harness_plugins WHERE id=$1 AND webhook_secret<>'' AND EXISTS(SELECT 1 FROM site_configs WHERE key='agent_chat_enabled' AND lower(btrim(value)) IN ('true','1'))`, id.String()).Scan(&encrypted, &branch, &version)
	if err != nil {
		return
	}
	secret, err := authhandler.DecryptProviderSecret(encrypted)
	if err != nil || secret == "" || !validPluginPush(r.Header, body, secret, branch) {
		return
	}
	task := jobs.NewPluginSyncTask(id.String(), "webhook", version)
	if _, err := h.d.PluginQueue.EnqueueContext(ctx, task, asynq.Queue(jobs.QueueHeavy), asynq.MaxRetry(3), asynq.Timeout(time.Minute)); err != nil {
		logctx.From(r.Context()).Error("enqueue plugin webhook", "error", err)
		_, recordErr := h.d.Store.pool.Exec(ctx, `UPDATE harness_plugins SET last_sync_at=clock_timestamp(),last_sync_trigger='webhook',last_sync_status='failed',last_sync_error='agent_plugin_queue_unavailable' WHERE id=$1 AND webhook_version=$2`, id.String(), version)
		if recordErr != nil {
			logctx.From(ctx).Warn("record plugin webhook queue failure", "error", recordErr)
		}
	}
}
