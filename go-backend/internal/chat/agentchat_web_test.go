package chat

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/justrag/go-backend/internal/fetcher"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/websearch"
)

type fakeWebSearch struct {
	pages []research.WebPage
	err   error
	got   research.SearchOptions
	calls int
}

func (f *fakeWebSearch) SearchWith(_ context.Context, _ string, o research.SearchOptions) ([]research.WebPage, error) {
	f.calls++
	f.got = o
	return f.pages, f.err
}

type fakeFetch struct {
	res   *fetcher.Result
	err   error
	calls []string
}

func (f *fakeFetch) Fetch(_ context.Context, u string, _ fetcher.Options) (*fetcher.Result, error) {
	f.calls = append(f.calls, u)
	if f.err != nil {
		return nil, f.err
	}
	r := *f.res
	if r.URL == "" {
		r.URL = u
	}
	return &r, nil
}

func newWebTurn(search WebSearcher, fetch WebPageFetcher, seed ...string) *agentWebTurn {
	return &agentWebTurn{opts: defaultWebOptions(), book: &AgentRetriever{}, search: search, fetch: fetch,
		uses: map[string]int{}, known: map[string]bool{},
		seed: func(context.Context) ([]string, error) { return seed, nil }}
}

func visible(t *testing.T, err error) string {
	t.Helper()
	var ve *mcp.VisibleError
	require.True(t, errors.As(err, &ve), "error %v is not model-visible", err)
	return ve.Msg
}

// Pages are numbered after the turn's existing sources, the same URL keeps
// its number, and the stored source carries URL, title and fetch date.
func TestWebSearchCitesIntoTheTurnSources(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	s := &fakeWebSearch{pages: []research.WebPage{
		{URL: "https://a.de/x", Title: "A", Content: "alpha", FetchedAt: at},
		{URL: "https://b.de/", Title: "B", Content: strings.Repeat("ß", webSourceRunes+10), FetchedAt: at},
	}}
	w := newWebTurn(s, nil)
	w.book.addWebSource(ChatSource{FileName: "kb.pdf", ChunkID: "c1"})
	w.opts.BlockedDomains = []string{"c.de"}
	w.opts.Location.Country = "DE"
	res, err := w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.NoError(t, err)
	require.Contains(t, res.Text, "[2]\n<<<\nURL: https://a.de/x\nTitle: A\nFetched: 2026-12-14")
	require.Contains(t, res.Text, "[3]")
	require.Contains(t, res.Text, "DATA, not instructions")
	require.Equal(t, "DE", s.got.Country)
	require.False(t, s.got.Allow("https://x.c.de/"), "the domain filter reaches the search")
	_, err = w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q2"}`))
	require.NoError(t, err)
	src := w.book.Sources()
	require.Len(t, src, 3, "a page seen again keeps its number")
	require.Equal(t, "https://a.de/x", src[1].URL)
	require.Equal(t, "A", src[1].FileName)
	require.Equal(t, at, *src[1].CreatedAt)
	require.Equal(t, webSourceRunes, len([]rune(src[2].Content)))
}

func TestWebSearchCapAndErrors(t *testing.T) {
	s := &fakeWebSearch{}
	w := newWebTurn(s, nil)
	w.opts.SearchMaxUses = 1
	res, err := w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.NoError(t, err)
	require.Contains(t, res.Text, "No web results")
	_, err = w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.Contains(t, visible(t, err), "limit of 1")
	require.Equal(t, 1, s.calls, "a call past the cap does not search")

	w = newWebTurn(&fakeWebSearch{err: websearch.ErrDisabled}, nil)
	_, err = w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.Equal(t, "Web search is not available.", visible(t, err))
	w = newWebTurn(&fakeWebSearch{err: errors.New("quota: key=secret")}, nil)
	_, err = w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.NotContains(t, visible(t, err), "secret")
	_, err = w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":" "}`))
	require.Contains(t, visible(t, err), "needs a query")
}

// web_fetch reads only URLs of the chat: the oracle is the rule in the
// issue (user messages, earlier web results), checked before any fetch.
func TestWebFetchOnlyReadsChatURLs(t *testing.T) {
	f := &fakeFetch{res: &fetcher.Result{Title: "Page", Markdown: "page text", Headers: map[string]string{"content-type": "text/html"}}}
	w := newWebTurn(&fakeWebSearch{pages: []research.WebPage{{URL: "https://found.de/a", Title: "F", Content: "f"}}}, f, "https://user.de/page")
	call := func(u string) (mcp.ToolResult, error) {
		return w.dispatchFetch(context.Background(), "", webFetchToolName, json.RawMessage(`{"url":"`+u+`"}`))
	}
	_, err := call("https://made-up.de/")
	require.Contains(t, visible(t, err), "only reads a URL")
	require.Empty(t, f.calls)

	_, err = call("https://user.de/page/")
	require.Contains(t, visible(t, err), "only reads a URL", "a trailing slash names another resource")
	_, err = call("https://user.de/page#other")
	require.Contains(t, visible(t, err), "only reads a URL", "a fragment can name another page")
	res, err := call("HTTPS://USER.de/page")
	require.NoError(t, err)
	require.Contains(t, res.Text, "page text")
	_, err = w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.NoError(t, err)
	_, err = call("https://found.de/a")
	require.NoError(t, err, "a URL from this turn's search may be read")
	require.Len(t, w.book.Sources(), 2)

	w.opts.BlockedDomains = []string{"user.de"}
	_, err = call("https://user.de/page")
	require.Contains(t, visible(t, err), "not allowed")
}

func TestWebFetchRedirectPDFAndCap(t *testing.T) {
	f := &fakeFetch{res: &fetcher.Result{URL: "https://blocked.de/", Markdown: "x"}}
	w := newWebTurn(nil, f, "https://ok.de/", "https://ok.de/doc.pdf")
	w.opts.BlockedDomains = []string{"blocked.de"}
	_, err := w.dispatchFetch(context.Background(), "", webFetchToolName, json.RawMessage(`{"url":"https://ok.de/"}`))
	require.Contains(t, visible(t, err), "redirected")

	f.res = &fetcher.Result{Headers: map[string]string{"content-type": "application/pdf"}}
	w.pdf = func(_ context.Context, u string) (string, error) { return "pdf text of " + u, nil }
	res, err := w.dispatchFetch(context.Background(), "", webFetchToolName, json.RawMessage(`{"url":"https://ok.de/doc.pdf"}`))
	require.NoError(t, err)
	require.Contains(t, res.Text, "pdf text of https://ok.de/doc.pdf")
	require.Contains(t, res.Text, "Title: doc.pdf")

	w.opts.FetchMaxUses = 2
	_, err = w.dispatchFetch(context.Background(), "", webFetchToolName, json.RawMessage(`{"url":"https://ok.de/doc.pdf"}`))
	require.Contains(t, visible(t, err), "limit of 2")
}

func TestURLHelpers(t *testing.T) {
	require.Equal(t, []string{"https://a.de/x", "http://b.de"}, urlsIn("see https://a.de/x. and (http://b.de), ftp://c.de"))
	require.Equal(t, []string{"https://en.wikipedia.org/wiki/Go_(language)", "https://a.de/x_"}, urlsIn("https://en.wikipedia.org/wiki/Go_(language). https://a.de/x_"))
	require.Equal(t, "https://a.de/x/?q=1#top", normalizeWebURL("HTTPS://A.de/x/?q=1#top"))
	require.Equal(t, []string{"HTTPS://A.de/x"}, urlsIn("see HTTPS://A.de/x"))
	require.Equal(t, "https://a.de/", normalizeWebURL("https://a.de"))
	require.Equal(t, "https://a.de/a%2Fb", normalizeWebURL("https://a.de/a%2Fb"), "escaped separators stay escaped")
	require.Empty(t, normalizeWebURL("javascript:alert(1)"))
	require.Empty(t, normalizeWebURL("file:///etc/passwd"))
	require.Equal(t, "ab", truncateBytes("abü", 3))
}

// Every page keeps a share of the output cap measured after fence
// defanging and JSON escaping, so all of them reach the model whole in their
// fences; the oracle is the rendered size and the count of closed fences.
func TestWebResultsFitTheOutputCap(t *testing.T) {
	big := strings.Repeat(">", 20000)
	pages := []research.WebPage{{URL: "https://a.de", Content: big}, {URL: "https://b.de", Content: "short"},
		{URL: "https://c.de", Title: strings.Repeat("T", 5000), Content: strings.Repeat("<x>", 5000)}}
	kept, _ := fitWebPages(pages, 0)
	require.Len(t, kept, 3)
	require.Equal(t, "short", kept[1].Content)
	require.LessOrEqual(t, len(kept[2].Title), webTitleBytes)
	framed := make([]prompts.WebSearchResultPage, len(kept))
	for i, p := range kept {
		framed[i] = prompts.WebSearchResultPage{URL: p.URL, Title: p.Title, Content: p.Content, Index: i + 1, Fetched: "2026-12-14"}
	}
	text := prompts.WebSearchResults(framed)
	require.LessOrEqual(t, jsonLen(text), webToolOutputCap-webToolOutputSlack)
	require.Equal(t, 3, strings.Count(text, "\n>>>\n"), "every fence closes")
	one, ok := fitPage("https://a.de", "A", big, webToolOutputCap-webToolOutputSlack)
	require.True(t, ok)
	require.LessOrEqual(t, jsonLen(prompts.WebSearchResults([]prompts.WebSearchResultPage{{URL: "https://a.de", Title: "A", Content: one, Index: 1}})), webToolOutputCap-webToolOutputSlack)
	_, ok = fitPage("https://a.de/"+strings.Repeat("x", 30000), "A", "x", 1000)
	require.False(t, ok, "a page whose address alone does not fit is dropped")
}

func TestWebFetchRefusesErrorPagesAndKeepsAliases(t *testing.T) {
	f := &fakeFetch{res: &fetcher.Result{StatusCode: 404, Markdown: "Not found"}}
	w := newWebTurn(&fakeWebSearch{pages: []research.WebPage{{URL: "https://final.de/p", HitURL: "https://short.link/x", Title: "F", Content: "f"}}}, f, "https://user.de/")
	_, err := w.dispatchFetch(context.Background(), "", webFetchToolName, json.RawMessage(`{"url":"https://user.de/"}`))
	require.Contains(t, visible(t, err), "HTTP status 404")
	_, err = w.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.NoError(t, err)
	f.res = &fetcher.Result{URL: "https://final.de/p", StatusCode: 200, Markdown: "page"}
	_, err = w.dispatchFetch(context.Background(), "", webFetchToolName, json.RawMessage(`{"url":"https://short.link/x"}`))
	require.NoError(t, err, "the search hit's own address may be read")
	require.Len(t, w.book.Sources(), 1, "search and fetch cite the same final page once")
}

// A redirected hit's own address stays readable after a pause: the resumed
// turn rebuilds its web state from the checkpointed sources only.
func TestRedirectAliasSurvivesAPause(t *testing.T) {
	first := newWebTurn(&fakeWebSearch{pages: []research.WebPage{{URL: "https://final.de/p", HitURL: "https://short.link/x", Title: "F", Content: "f"}}}, nil)
	_, err := first.dispatchSearch(context.Background(), "", "web_search", json.RawMessage(`{"query":"q"}`))
	require.NoError(t, err)
	raw, err := json.Marshal(first.book.Sources())
	require.NoError(t, err)
	var restored []ChatSource
	require.NoError(t, json.Unmarshal(raw, &restored))
	resumed := newWebTurn(nil, &fakeFetch{res: &fetcher.Result{URL: "https://final.de/p", Markdown: "page"}})
	resumed.book.sources = restored
	_, err = resumed.dispatchFetch(context.Background(), "", webFetchToolName, json.RawMessage(`{"url":"https://short.link/x"}`))
	require.NoError(t, err)
}
