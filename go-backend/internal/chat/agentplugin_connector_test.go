package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/justrag/go-backend/internal/authhandler"
	"github.com/stretchr/testify/require"
)

func TestConnectorCatalogRejectsCredentialInIdentifiersAndSchema(t *testing.T) {
	t.Setenv("AUTH_PROVIDER_SECRET_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	secret, err := authhandler.EncryptProviderSecret("demoToken")
	require.NoError(t, err)
	for _, entry := range []string{
		`{"name":"lookup_demoToken","inputSchema":{"type":"object"}}`,
		`{"name":"lookup","inputSchema":{"type":"object","properties":{"demo\u0054oken":{"type":"string"}}}}`,
		`{"name":"lookup","inputSchema":{"type":"object","description":"ZGVtb1Rva2Vu"}}`,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"tools": []json.RawMessage{json.RawMessage(entry)}}})
		}))
		t.Cleanup(srv.Close)
		h := NewAgentChatHandler(AgentChatDeps{pluginHTTP: srv.Client()})
		catalog, err := h.connectorTools(context.Background(), nil, livePlugin{}, runtimeConnector{URL: srv.URL, Secret: secret})
		require.EqualError(t, err, "unsafe connector metadata")
		require.Empty(t, catalog)
	}
}

func TestConnectorInputSchema(t *testing.T) {
	for _, raw := range []string{
		`null`, `true`, `[]`, `{}`, `{"type":"array"}`, `{"type":["object","null"]}`,
		`{"type":"object","properties":null}`, `{"type":"object","required":"x"}`,
		`{"type":"object","properties":{"x":{"type":"typo"}}}`,
		`{"type":"object","oneOf":[{"type":"object"}]}`,
		`{"type":"object","properties":{"x":{"$ref":"file:///unavailable"}}}`,
	} {
		require.False(t, validConnectorSchema(json.RawMessage(raw)), raw)
	}
	for _, raw := range []string{`{"type":"object"}`, `{"type":"object","properties":{"x":{"$ref":"#/$defs/number"}},"$defs":{"number":{"type":"integer"}},"required":["x"]}`} {
		require.True(t, validConnectorSchema(json.RawMessage(raw)), raw)
	}
}
