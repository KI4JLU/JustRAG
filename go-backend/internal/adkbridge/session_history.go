package adkbridge

import (
	"context"
	"maps"

	"github.com/jackc/pgx/v5"
	"google.golang.org/adk/v2/session"
)

// SessionHistory projects stored events for the next invocation. An embedding
// application can substitute its committed transcript for a previous run.
type SessionHistory interface {
	Project(ctx context.Context, req *session.GetRequest, events []*session.Event) ([]*session.Event, error)
}

// WithHistory returns a session service using the given transcript projection.
func (s *PGSessionService) WithHistory(history SessionHistory) *PGSessionService {
	return &PGSessionService{pool: s.pool, history: history}
}

// WithFullHistory keeps previous detached invocations available to ADK tail
// retention. A transaction binds all reads and writes to a locked chat.
func (s *PGSessionService) WithFullHistory(history SessionHistory, tx pgx.Tx) *PGSessionService {
	out := &PGSessionService{pool: s.pool, fullHistory: true, history: history}
	if tx != nil {
		out.pool = tx
	}
	return out
}

type sessionRunKey struct{}

type sessionRun struct {
	id, parent   string
	interruptIDs []string
}

// WithSessionRun associates ADK events with a detached run. parent is the
// paused invocation whose original ADK events are needed for a resume.
func WithSessionRun(ctx context.Context, id, parent string, interruptIDs ...string) context.Context {
	return context.WithValue(ctx, sessionRunKey{}, sessionRun{id: id, parent: parent, interruptIDs: interruptIDs})
}

// SessionRun identifies the current detached run and the pause being resumed.
func SessionRun(ctx context.Context) (id, parent string) {
	run, _ := ctx.Value(sessionRunKey{}).(sessionRun)
	return run.id, run.parent
}

type resumeLookupKey struct{}

// WithResumeLookup selects the events that validate the requested approvals.
func WithResumeLookup(ctx context.Context, interruptIDs []string) context.Context {
	return context.WithValue(ctx, resumeLookupKey{}, interruptIDs)
}

// SessionRunMetadata is the custom metadata key that names a saved event's run.
const SessionRunMetadata = "justrag.detachedRunId"

// EventRun returns the server-assigned detached run ID of a saved ADK event.
func EventRun(ev *session.Event) string {
	id, _ := ev.CustomMetadata[SessionRunMetadata].(string)
	return id
}

func tagSessionEvent(ctx context.Context, ev *session.Event) *session.Event {
	id, _ := SessionRun(ctx)
	if id == "" {
		return ev
	}
	out := *ev
	out.CustomMetadata = make(map[string]any, len(ev.CustomMetadata)+1)
	maps.Copy(out.CustomMetadata, ev.CustomMetadata)
	out.CustomMetadata[SessionRunMetadata] = id
	return &out
}
