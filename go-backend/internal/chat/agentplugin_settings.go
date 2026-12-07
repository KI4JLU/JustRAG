package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agui"
	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/justrag/go-backend/internal/pgxutil"
)

var errPluginSecret = &agui.InputError{Status: 503, Code: "agent_plugin_secret_unavailable"}

type credentialInput struct {
	Username string  `json:"username"`
	Token    *string `json:"token"`
}

func (c *credentialInput) UnmarshalJSON(data []byte) error {
	if string(data) == `""` {
		c.Token = new(string)
		return nil
	}
	type fields credentialInput
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode((*fields)(c))
}

type pluginSyncSettings struct {
	Credential   *credentialInput `json:"credential"`
	SyncSchedule *string          `json:"sync_schedule"`
	AutoActivate *bool            `json:"auto_activate"`
}

func pluginUpdateError(err error) error {
	if pgxutil.IsUniqueViolation(err) {
		return &agui.InputError{Status: 409, Code: "agent_plugin_exists"}
	}
	return err
}

func applyPluginSettings(ctx context.Context, tx pgx.Tx, id string, in pluginSyncSettings, diff map[string]any) error {
	var encrypted *string
	if c := in.Credential; c != nil {
		if c.Token == nil || len(*c.Token) > 4096 || len(c.Username) > 255 || strings.ContainsAny(*c.Token, "\r\n\x00") || strings.ContainsAny(c.Username, ":\r\n\x00") {
			return errPluginInput
		}
		v := ""
		if *c.Token != "" {
			raw, err := json.Marshal(c)
			if err != nil {
				return err
			}
			v, err = authhandler.EncryptProviderSecret(string(raw))
			if err != nil {
				return errPluginSecret
			}
		}
		encrypted = &v
		diff["credential_updated"] = true
	}
	if in.SyncSchedule != nil {
		if *in.SyncSchedule != "nightly" && *in.SyncSchedule != "manual" {
			return errPluginInput
		}
		diff["sync_schedule"] = *in.SyncSchedule
	}
	if in.AutoActivate != nil {
		diff["auto_activate"] = *in.AutoActivate
	}
	_, err := tx.Exec(ctx, `UPDATE harness_plugins SET credential=COALESCE($2,credential),
 next_sync_at=CASE WHEN $3::text IS NOT NULL AND $3<>sync_schedule THEN NULL ELSE next_sync_at END,
 sync_schedule=COALESCE($3,sync_schedule),auto_activate=COALESCE($4,auto_activate) WHERE id=$1`, id, encrypted, in.SyncSchedule, in.AutoActivate)
	return err
}

func setPluginWebhook(ctx context.Context, tx pgx.Tx, id string, enable bool) (string, error) {
	var secret string
	if enable {
		var buf [32]byte
		rand.Read(buf[:])
		secret = base64.RawURLEncoding.EncodeToString(buf[:])
	}
	encrypted, err := authhandler.EncryptProviderSecret(secret)
	if err != nil {
		return "", errPluginSecret
	}
	_, err = tx.Exec(ctx, `UPDATE harness_plugins SET webhook_secret=$2,webhook_version=gen_random_uuid() WHERE id=$1`, id, encrypted)
	return secret, err
}
