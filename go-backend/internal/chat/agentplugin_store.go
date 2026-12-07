package chat

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/justrag/go-backend/internal/agentplugin"
	"github.com/justrag/go-backend/internal/agui"
)

var (
	errPluginInput   = &agui.InputError{Status: 400, Code: "invalid_agent_plugin"}
	errPluginSource  = &agui.InputError{Status: 403, Code: "agent_plugin_source_denied"}
	errPluginMissing = &agui.InputError{Status: 404, Code: "agent_plugin_not_found"}
)

type pluginSummary struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	Repository     string  `json:"repository_url"`
	Branch         string  `json:"branch"`
	Enabled        bool    `json:"enabled"`
	AvailableTo    string  `json:"available_to"`
	LiveCommit     *string `json:"live_commit"`
	NewestCommit   *string `json:"newest_commit"`
	Description    string  `json:"description"`
	State          string  `json:"state"`
	AgentCount     int     `json:"agent_count"`
	SkillCount     int     `json:"skill_count"`
	ConnectorCount int     `json:"connector_count"`
}
type pluginConnector struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Enabled   bool   `json:"enabled"`
	Policy    string `json:"policy"`
	HasSecret bool   `json:"has_secret"`
}
type pluginRevision struct {
	Commit    string    `json:"commit"`
	FetchedAt time.Time `json:"fetched_at"`
}
type pluginDetail struct {
	pluginSummary
	Live      *agentplugin.Snapshot `json:"live"`
	Draft     *agentplugin.Snapshot `json:"draft"`
	Revisions []pluginRevision      `json:"revisions"`
	Settings  []pluginConnector     `json:"connector_settings"`
}

const pluginSummarySQL = `SELECT p.id::text,p.name,p.repository_url,p.branch,p.enabled,p.available_to,p.live_commit,p.newest_commit,
 COALESCE(s.content->'manifest'->>'description',''),
 CASE WHEN p.live_commit=p.newest_commit THEN 'synced' ELSE 'draft' END,
 COALESCE(jsonb_array_length(s.content->'agents'),0),COALESCE(jsonb_array_length(s.content->'skills'),0),
 (SELECT count(*) FROM jsonb_object_keys(s.content->'connectors'))
 FROM harness_plugins p LEFT JOIN harness_plugin_snapshots s ON s.plugin_id=p.id AND s.commit=p.newest_commit`

func scanPlugin(row pgx.Row) (pluginSummary, error) {
	var p pluginSummary
	err := row.Scan(&p.ID, &p.Name, &p.Repository, &p.Branch, &p.Enabled, &p.AvailableTo, &p.LiveCommit, &p.NewestCommit, &p.Description, &p.State, &p.AgentCount, &p.SkillCount, &p.ConnectorCount)
	return p, err
}

func readPlugin(ctx context.Context, tx pgx.Tx, id string) (pluginDetail, error) {
	d := pluginDetail{Settings: []pluginConnector{}, Revisions: []pluginRevision{}}
	p, err := scanPlugin(tx.QueryRow(ctx, pluginSummarySQL+" WHERE p.id=$1", id))
	if err != nil {
		return d, err
	}
	d.pluginSummary = p
	rows, err := tx.Query(ctx, `SELECT commit,fetched_at,CASE WHEN commit IN ($2,$3) THEN content END FROM harness_plugin_snapshots WHERE plugin_id=$1 ORDER BY fetched_at DESC,commit`, id, p.LiveCommit, p.NewestCommit)
	if err != nil {
		return d, err
	}
	var rev pluginRevision
	var snap *agentplugin.Snapshot
	_, err = pgx.ForEachRow(rows, []any{&rev.Commit, &rev.FetchedAt, &snap}, func() error {
		d.Revisions = append(d.Revisions, rev)
		if p.LiveCommit != nil && rev.Commit == *p.LiveCommit {
			d.Live = snap
		} else if p.NewestCommit != nil && rev.Commit == *p.NewestCommit {
			d.Draft = snap
		}
		return nil
	})
	if err != nil {
		return d, err
	}
	rows, err = tx.Query(ctx, `SELECT DISTINCT e.key,e.value->>'url',COALESCE(c.enabled,false),COALESCE(c.policy,'always_ask'),COALESCE(c.secret<>'',false)
 FROM harness_plugin_snapshots s CROSS JOIN LATERAL jsonb_each(s.content->'connectors') e
 LEFT JOIN harness_plugin_connectors c ON c.plugin_id=s.plugin_id AND c.name=e.key AND c.url=e.value->>'url'
 WHERE s.plugin_id=$1 AND s.commit IN ($2,$3) ORDER BY 1,2`, id, p.LiveCommit, p.NewestCommit)
	if err != nil {
		return d, err
	}
	var c pluginConnector
	_, err = pgx.ForEachRow(rows, []any{&c.Name, &c.URL, &c.Enabled, &c.Policy, &c.HasSecret}, func() error {
		d.Settings = append(d.Settings, c)
		return nil
	})
	return d, err
}

func pluginSources(ctx context.Context, db agentChatQuery, lock bool) ([]string, error) {
	var raw string
	query := `SELECT COALESCE(value,'') FROM site_configs WHERE key=$1`
	if lock {
		query += " FOR SHARE"
	}
	err := db.QueryRow(ctx, query, agentplugin.SourcesKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return agentplugin.ParseSources(raw)
}
func checkPluginSource(ctx context.Context, tx pgx.Tx, src string) error {
	entries, err := pluginSources(ctx, tx, true)
	if err != nil {
		return err
	}
	if !agentplugin.Allowed(entries, src) {
		return errPluginSource
	}
	return nil
}
