package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/adk/v2/tool"

	"github.com/justrag/go-backend/internal/adkbridge"
	"github.com/justrag/go-backend/internal/fetcher"
	"github.com/justrag/go-backend/internal/logctx"
	"github.com/justrag/go-backend/internal/mcp"
	"github.com/justrag/go-backend/internal/parser"
	"github.com/justrag/go-backend/internal/pgxutil"
	"github.com/justrag/go-backend/internal/prompts"
	"github.com/justrag/go-backend/internal/research"
	"github.com/justrag/go-backend/internal/websearch"
)

const webFetchToolName = "web_fetch"

// citeThisAnswer ends every citing tool's description: each answer numbers
// its sources from [1] again and lists only those, so a number from an
// earlier answer would point at nothing (or at the wrong page).
const citeThisAnswer = " Numbers start again with every answer: cite only results from this answer, never a number from an earlier one."

// Page budgets: the text the model gets per page. web_search reads several
// pages per call, web_fetch one page in full.
const (
	webSearchPageBytes = 5000
	webFetchPageBytes  = 20000
	// webToolOutputCap is the serialized result cap of both web tools
	// (outputCap); webToolOutputSlack leaves room for the JSON envelope.
	webToolOutputCap   = 24 << 10
	webTitleBytes      = 300
	webToolOutputSlack = 512
	// webSourceRunes caps the page text stored with a cited source.
	webSourceRunes = 2000
	// webFetchPDFBytes caps a PDF download.
	webFetchPDFBytes = 20 << 20
	webFetchTimeout  = 30 * time.Second
	webSearchTimeout = 90 * time.Second
)

const agentWebSearchSchema = `{"type":"object","properties":{"query":{"type":"string","description":"What to search the web for."}},"required":["query"]}`
const agentWebFetchSchema = `{"type":"object","properties":{"url":{"type":"string","description":"The exact URL to read. Only URLs from the user's messages or from earlier web_search or web_fetch results."}},"required":["url"]}`

// WebSearcher is research.WebClient's search.
type WebSearcher interface {
	SearchWith(ctx context.Context, query string, opts research.SearchOptions) ([]research.WebPage, error)
}

// WebPageFetcher is fetcher.Fetcher's fetch.
type WebPageFetcher interface {
	Fetch(ctx context.Context, rawURL string, opts fetcher.Options) (*fetcher.Result, error)
}

// agentWebTurn holds one turn's web tools: the agent's options, the source
// book the pages are numbered into, the call counts and the URLs web_fetch
// may read.
type agentWebTurn struct {
	opts WebOptions
	lang string
	book *AgentRetriever
	// results keeps the full text of shortened pages; nil keeps none.
	results *savedResults
	search  WebSearcher
	fetch   WebPageFetcher
	// seed loads the URLs of the chat so far (user messages and earlier
	// web sources); called once, on the first web_fetch.
	seed func(ctx context.Context) ([]string, error)
	// ownURLsOnly keeps web_fetch to seed and this turn's own results, not
	// the answer's other sources (a sub-agent).
	ownURLsOnly bool
	// pdf downloads and extracts a PDF; a test seam.
	pdf func(ctx context.Context, rawURL string) (string, error)

	mu     sync.Mutex
	uses   map[string]int
	known  map[string]bool
	seeded bool
}

// newWebTurn builds the turn's web state: the agent's options, the source
// book and the call counts (props.webUses survives a pause).
func (h *AgentChatHandler) newWebTurn(def *AgentDefinition, props agentChatProps) *agentWebTurn {
	uses := props.webUses
	if uses == nil {
		uses = map[string]int{}
	}
	w := &agentWebTurn{opts: def.Web.withDefaults(), lang: props.language, book: props.book, results: props.results, search: h.d.WebSearch, fetch: h.d.WebFetcher,
		uses: uses, known: map[string]bool{}}
	if w.book == nil {
		w.book = &AgentRetriever{}
	}
	if h.d.Store != nil && props.chatID != "" {
		chatID := props.chatID
		w.seed = func(ctx context.Context) ([]string, error) { return h.d.Store.chatURLs(ctx, chatID) }
	}
	return w
}

// webTools returns the turn's web_search and web_fetch tools that are
// available and not blocked, each with its level's approval mode.
func (h *AgentChatHandler) webTools(ctx context.Context, def *AgentDefinition, w *agentWebTurn) []tool.Tool {
	if def.WebInvalid {
		return nil
	}
	var out []tool.Tool
	location := w.locationLine()
	if l := def.ToolLevel("web_search"); l != ToolBlock && h.webUnavailable(ctx, "web_search") == "" {
		out = append(out, adkbridge.NewTool(adkbridge.ToolSpec{
			Name: "web_search",
			Description: "Search the public web and read the top pages. Use it for current or general facts the conversation and topic do not hold; " +
				"search again with a refined query when the first results are not enough. Results are numbered like the other sources; cite them as [n]." + citeThisAnswer + location,
			InputSchema: json.RawMessage(agentWebSearchSchema),
			Policy:      withApproval(adkbridge.PolicyFor("web_search"), l),
		}, w.dispatchSearch))
	}
	if l := def.ToolLevel(webFetchToolName); l != ToolBlock && h.webUnavailable(ctx, webFetchToolName) == "" {
		out = append(out, adkbridge.NewTool(adkbridge.ToolSpec{
			Name: webFetchToolName,
			Description: "Read one web page or PDF in full. Only for a URL the user wrote or an earlier web_search or web_fetch result returned; never a URL you made up. " +
				"The page is numbered like the other sources; cite it as [n]." + citeThisAnswer,
			InputSchema: json.RawMessage(agentWebFetchSchema),
			Policy:      withApproval(adkbridge.PolicyFor(webFetchToolName), l),
		}, w.dispatchFetch))
	}
	return out
}

func withApproval(p adkbridge.ToolPolicy, l ToolLevel) adkbridge.ToolPolicy {
	p.Approval = l.approval()
	return p
}

func (w *agentWebTurn) locationLine() string {
	loc := w.opts.Location
	parts := slices.DeleteFunc([]string{loc.City, loc.Region, loc.Country}, func(s string) bool { return s == "" })
	if len(parts) == 0 {
		return ""
	}
	return " The user's approximate location is " + strings.Join(parts, ", ") + "; add it to a query only when the question is local."
}

// use counts one call of name, or refuses it past the agent's cap.
func (w *agentWebTurn) use(name string) error {
	limit := w.opts.SearchMaxUses
	if name == webFetchToolName {
		limit = w.opts.FetchMaxUses
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.uses[name] >= limit {
		return &mcp.VisibleError{Msg: fmt.Sprintf("The %s limit of %d calls for this answer is reached. Answer with the sources you have.", name, limit)}
	}
	w.uses[name]++
	return nil
}

func (w *agentWebTurn) dispatchSearch(ctx context.Context, _, _ string, raw json.RawMessage) (mcp.ToolResult, error) {
	var a struct {
		Query string `json:"query"`
	}
	if json.Unmarshal(raw, &a) != nil || strings.TrimSpace(a.Query) == "" {
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: "web_search needs a query."}
	}
	if err := w.use("web_search"); err != nil {
		return mcp.ToolResult{}, err
	}
	// Out of time, the search returns the pages it has read by then.
	searchCtx, cancel := context.WithTimeout(ctx, webSearchTimeout)
	defer cancel()
	opts := w.searchOptions()
	reserve := 0
	if w.results != nil {
		opts.MaxBytes, reserve = webSavedPageBytes, fullTextReserve
	}
	pages, err := w.search.SearchWith(searchCtx, a.Query, opts)
	if err != nil {
		logctx.From(ctx).Warn("agentchat: web_search failed", "error", err)
		if websearch.IsUnavailable(err) {
			return mcp.ToolResult{}, &mcp.VisibleError{Msg: "Web search is not available."}
		}
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: "The web search failed. Try another query or answer without it."}
	}
	if len(pages) == 0 {
		return mcp.ToolResult{Text: "No web results. Try another query."}, nil
	}
	pages, full := fitWebPages(pages, reserve)
	framed := make([]prompts.WebSearchResultPage, len(pages))
	for i, p := range pages {
		framed[i] = w.cite(p.URL, p.HitURL, p.Title, p.Content, p.FetchedAt)
	}
	return mcp.ToolResult{Text: w.results.webText(ctx, "web_search", webSavedPageBytes, framed, full)}, nil
}

// fitWebPages trims each page to an equal share of the tool output cap,
// measured on the final rendered page (fence-defanged, JSON-escaped, the
// header counted per page), so every page reaches the model whole in its
// fence and none is cited unseen. A page whose URL and title alone do not
// fit its share is dropped. reserve is kept free per page for a note. full are
// the untrimmed texts of the returned pages.
func fitWebPages(pages []research.WebPage, reserve int) (out []research.WebPage, full []string) {
	if len(pages) == 0 {
		return pages, nil
	}
	share := (webToolOutputCap-webToolOutputSlack)/len(pages) - reserve
	out = make([]research.WebPage, 0, len(pages))
	for _, p := range pages {
		p.Title = truncateBytes(p.Title, webTitleBytes)
		if content, ok := fitPage(p.URL, p.Title, truncateBytes(p.Content, webSearchPageBytes), share); ok {
			full = append(full, p.Content)
			p.Content = content
			out = append(out, p)
		}
	}
	return out, full
}

// fitPage returns the longest prefix of content whose rendered result (one
// page with the header) stays within budget bytes.
func fitPage(pageURL, title, content string, budget int) (string, bool) {
	size := func(c string) int {
		return jsonLen(prompts.WebSearchResults([]prompts.WebSearchResultPage{{URL: pageURL, Title: title, Content: c, Index: 9999, Fetched: "2006-01-02"}}))
	}
	if size("") > budget {
		return "", false
	}
	if size(content) <= budget {
		return content, true
	}
	lo, hi := 0, len(content)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if size(truncateBytes(content, mid)) <= budget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return truncateBytes(content, lo), true
}

func jsonLen(s string) int {
	b, _ := json.Marshal(s)
	return len(b)
}

func (w *agentWebTurn) searchOptions() research.SearchOptions {
	return research.SearchOptions{Lang: w.lang, Country: w.opts.Location.Country, Allow: w.opts.allowsURL,
		MaxBytes: webSearchPageBytes, Stateless: true}
}

// dispatchAction is the dead-end "web" action of an agent turn: the user
// chose a web search, so it neither asks nor counts, but the agent's domain
// lists, location and cookie-free fetching apply as for the tool.
func (w *agentWebTurn) dispatchAction(ctx context.Context, _, _ string, raw json.RawMessage) (mcp.ToolResult, error) {
	var a struct {
		Query string `json:"query"`
	}
	if json.Unmarshal(raw, &a) != nil || strings.TrimSpace(a.Query) == "" {
		return mcp.ToolResult{}, errors.New("web action: query is required")
	}
	pages, err := w.search.SearchWith(ctx, a.Query, w.searchOptions())
	if err != nil {
		return mcp.ToolResult{}, fmt.Errorf("web action: %w", err)
	}
	framed := make([]prompts.WebSearchResultPage, len(pages))
	for i, p := range pages {
		framed[i] = prompts.WebSearchResultPage{URL: p.URL, Title: pgxutil.Text(p.Title), Content: pgxutil.Text(p.Content)}
	}
	return mcp.ToolResult{Text: prompts.WebSearchResults(framed), Meta: map[string]any{"page_count": len(pages)}}, nil
}

// cite numbers a page into the turn's sources, lets web_fetch read its URL,
// and returns it framed for the model.
func (w *agentWebTurn) cite(rawURL, redirectedFrom, title, content string, fetched time.Time) prompts.WebSearchResultPage {
	// A page can carry NUL bytes or broken UTF-8, which the stored sources and events refuse.
	title, content = pgxutil.Text(title), pgxutil.Text(content)
	if fetched.IsZero() {
		fetched = time.Now().UTC()
	}
	stored := content
	if utf8.RuneCountInString(stored) > webSourceRunes {
		stored = string([]rune(stored)[:webSourceRunes])
	}
	at := fetched.UTC()
	if redirectedFrom == rawURL {
		redirectedFrom = ""
	}
	idx := w.book.addWebSource(ChatSource{FileName: title, URL: rawURL, RedirectedFrom: redirectedFrom, Content: stored, CreatedAt: &at})
	w.mu.Lock()
	w.known[normalizeWebURL(rawURL)] = true
	if redirectedFrom != "" {
		// The search result's own address names the same page.
		w.known[normalizeWebURL(redirectedFrom)] = true
	}
	w.mu.Unlock()
	return prompts.WebSearchResultPage{URL: rawURL, Title: title, Content: content, Index: idx, Fetched: at.Format(time.DateOnly)}
}

func (w *agentWebTurn) dispatchFetch(ctx context.Context, _, _ string, raw json.RawMessage) (mcp.ToolResult, error) {
	var a struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(raw, &a) != nil || strings.TrimSpace(a.URL) == "" {
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: "web_fetch needs a url."}
	}
	target := strings.TrimSpace(a.URL)
	ok, err := w.mayFetch(ctx, target)
	if err != nil {
		return mcp.ToolResult{}, err
	}
	if !ok {
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: "web_fetch only reads a URL the user wrote or an earlier web_search or web_fetch result returned."}
	}
	if !w.opts.allowsURL(target) {
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: "This domain is not allowed for web access."}
	}
	if err := w.use(webFetchToolName); err != nil {
		return mcp.ToolResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, webFetchTimeout)
	defer cancel()
	title, content, final, fetched, err := w.read(ctx, target)
	if err != nil {
		var ve *mcp.VisibleError
		if errors.As(err, &ve) {
			return mcp.ToolResult{}, err
		}
		logctx.From(ctx).Warn("agentchat: web_fetch failed", "error", err)
		if ctx.Err() != nil {
			return mcp.ToolResult{}, &mcp.VisibleError{Msg: "The page took too long to load."}
		}
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: "The page could not be read."}
	}
	title = truncateBytes(title, webTitleBytes)
	fitted, ok := fitPage(final, title, truncateBytes(content, webFetchPageBytes), webToolOutputCap-webToolOutputSlack-fullTextReserve)
	if !ok {
		return mcp.ToolResult{}, &mcp.VisibleError{Msg: "The page could not be read."}
	}
	pages := []prompts.WebSearchResultPage{w.cite(final, "", title, fitted, fetched)}
	return mcp.ToolResult{Text: w.results.webText(ctx, webFetchToolName, 0, pages, []string{content})}, nil
}

// read fetches target: an HTML page as extracted text, a PDF as its text.
func (w *agentWebTurn) read(ctx context.Context, target string) (title, content, final string, fetched time.Time, err error) {
	// The domain lists apply to every hop and every browser request, not
	// only to the URL the model named.
	ctx = fetcher.WithURLPolicy(ctx, w.opts.allowsURL)
	res, err := w.fetch.Fetch(ctx, target, fetcher.Options{Mode: fetcher.ModeAuto, Timeout: webFetchTimeout, Stateless: true})
	if errors.Is(err, fetcher.ErrURLRefused) {
		return "", "", "", time.Time{}, &mcp.VisibleError{Msg: "The page redirected to a domain that is not allowed for web access."}
	}
	if err != nil {
		return "", "", "", time.Time{}, fmt.Errorf("fetch: %w", err)
	}
	if res.StatusCode >= 400 {
		return "", "", "", time.Time{}, &mcp.VisibleError{Msg: fmt.Sprintf("The page answered with HTTP status %d.", res.StatusCode)}
	}
	final = res.URL
	if final == "" {
		final = target
	}
	if !w.opts.allowsURL(final) {
		return "", "", "", time.Time{}, &mcp.VisibleError{Msg: "The page redirected to a domain that is not allowed for web access."}
	}
	if isPDF(res, final) {
		pdf := w.pdf
		if pdf == nil {
			pdf = fetchPDFText
		}
		text, err := pdf(ctx, final)
		if err != nil {
			return "", "", "", time.Time{}, err
		}
		return fileNameOf(final), text, final, res.FetchedAt, nil
	}
	content = strings.TrimSpace(res.Markdown)
	if content == "" {
		return "", "", "", time.Time{}, &mcp.VisibleError{Msg: "The page has no readable text."}
	}
	title = strings.TrimSpace(res.Title)
	if title == "" {
		title = final
	}
	return title, content, final, res.FetchedAt, nil
}

func isPDF(res *fetcher.Result, final string) bool {
	if mt, _, err := mime.ParseMediaType(res.Headers["content-type"]); err == nil {
		if mt == "application/pdf" {
			return true
		}
		if strings.HasPrefix(mt, "text/") || strings.Contains(mt, "html") || strings.Contains(mt, "xml") {
			return false
		}
	}
	u, err := url.Parse(final)
	return err == nil && strings.HasSuffix(strings.ToLower(u.Path), ".pdf")
}

func fileNameOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	if i := strings.LastIndex(u.Path, "/"); i >= 0 && i < len(u.Path)-1 {
		return u.Path[i+1:]
	}
	return u.Host
}

// fetchPDFText downloads a PDF over the SSRF-safe client and extracts its
// text with the ingest parser (pdftotext).
func fetchPDFText(ctx context.Context, rawURL string) (string, error) {
	if err := fetcher.ValidateURL(ctx, rawURL); err != nil {
		return "", &mcp.VisibleError{Msg: "This address cannot be read."}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("pdf request: %w", err)
	}
	client := fetcher.SafeHTTPClient(webFetchTimeout)
	// Every hop passes the SSRF check and the caller's URL policy (ctx).
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("pdf download: too many redirects")
		}
		return fetcher.ValidateURL(r.Context(), r.URL.String())
	}
	resp, err := client.Do(req)
	if errors.Is(err, fetcher.ErrURLRefused) {
		return "", &mcp.VisibleError{Msg: "The page redirected to a domain that is not allowed for web access."}
	}
	if err != nil {
		return "", fmt.Errorf("pdf download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("pdf download: status %d", resp.StatusCode)
	}
	f, err := os.CreateTemp("", "web-fetch-*.pdf")
	if err != nil {
		return "", fmt.Errorf("pdf temp file: %w", err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(resp.Body, webFetchPDFBytes+1))
	if err != nil {
		return "", fmt.Errorf("pdf download: %w", err)
	}
	if n > webFetchPDFBytes {
		return "", &mcp.VisibleError{Msg: "The PDF is too large to read."}
	}
	parsed, err := (&parser.PDFParser{}).Parse(ctx, parser.ParseContext{FilePath: f.Name(), FileName: fileNameOf(rawURL), MimeType: "application/pdf", FileSize: n})
	if err != nil {
		return "", fmt.Errorf("pdf parse: %w", err)
	}
	if strings.TrimSpace(parsed.Text) == "" {
		return "", &mcp.VisibleError{Msg: "The PDF has no readable text."}
	}
	return parsed.Text, nil
}

// mayFetch reports whether target is a URL of the chat: from a user
// message, an earlier web source, or this turn's web results.
func (w *agentWebTurn) mayFetch(ctx context.Context, target string) (bool, error) {
	key := normalizeWebURL(target)
	if key == "" {
		return false, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ownURLsOnly {
		// Every time: sub-agents add pages while the answer runs.
		for _, s := range w.book.Sources() {
			for _, u := range []string{s.URL, s.RedirectedFrom} {
				if u != "" {
					w.known[normalizeWebURL(u)] = true
				}
			}
		}
	}
	if !w.seeded {
		if w.seed != nil {
			urls, err := w.seed(ctx)
			if err != nil {
				// Not kept: the next call reads them again, as this one may
				// be a sub-agent's that ran out of time.
				logctx.From(ctx).Warn("agentchat: web_fetch url seed", "error", err)
				return false, errors.New("web_fetch: read chat urls")
			}
			for _, u := range urls {
				w.known[normalizeWebURL(u)] = true
			}
		}
		w.seeded = true
	}
	return w.known[key], nil
}

// knownURLs are the addresses this turn may read so far.
func (w *agentWebTurn) knownURLs() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Sorted(maps.Keys(w.known))
}

// fetchable returns those of urls this turn may fetch.
func (w *agentWebTurn) fetchable(ctx context.Context, urls []string) ([]string, error) {
	var out []string
	for _, u := range urls {
		ok, err := w.mayFetch(ctx, u)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, u)
		}
	}
	return out, nil
}

// webURLPattern finds http(s) URLs in message text.
var webURLPattern = regexp.MustCompile(`(?i)https?://[^\s<>"'\x60]+`)

// urlsIn returns the URLs in text without the prose punctuation that
// follows them: trailing .,;:!? and a closing bracket the URL did not open.
func urlsIn(text string) []string {
	found := webURLPattern.FindAllString(text, -1)
	for i, u := range found {
		for {
			trimmed := strings.TrimRight(u, ".,;:!?")
			if n := len(trimmed); n > 0 {
				if open, ok := map[byte]byte{')': '(', ']': '[', '}': '{'}[trimmed[n-1]]; ok &&
					strings.Count(trimmed, string(open)) < strings.Count(trimmed, string(trimmed[n-1])) {
					trimmed = trimmed[:n-1]
				}
			}
			if trimmed == u {
				break
			}
			u = trimmed
		}
		found[i] = u
	}
	return found
}

// normalizeWebURL is the comparison key of a URL: scheme and host lower
// case, an empty path read as "/". Path escaping, a trailing slash and the
// fragment stay (a hash-routed app renders another page per fragment), so
// the key never names another resource. "" for anything but http(s).
func normalizeWebURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if u.Path == "" && u.RawPath == "" {
		u.Path = "/"
	}
	return u.String()
}

// chatURLs lists the URLs web_fetch may read in chatID: every URL in a
// user message and every cited web page of an answer.
func (s *PGStore) chatURLs(ctx context.Context, chatID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT role, content, COALESCE(sources,'[]'::jsonb) FROM messages WHERE chat_id=$1`, chatID)
	if err != nil {
		return nil, fmt.Errorf("chat urls: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var role, content string
		var sources []ChatSource
		if err := rows.Scan(&role, &content, &sources); err != nil {
			return nil, fmt.Errorf("chat urls: %w", err)
		}
		if role == "user" {
			out = append(out, urlsIn(content)...)
		}
		for _, src := range sources {
			for _, u := range []string{src.URL, src.RedirectedFrom} {
				if u != "" {
					out = append(out, u)
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("chat urls: %w", err)
	}
	return out, nil
}

func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// addWebSource numbers a web page into the turn's sources; a URL seen
// before keeps its first number.
func (r *AgentRetriever) addWebSource(s ChatSource) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.IndexFunc(r.sources, func(x ChatSource) bool { return x.URL != "" && x.URL == s.URL }); i >= 0 {
		return r.sources[i].Index
	}
	s.Index = len(r.sources) + 1
	r.sources = append(r.sources, s)
	return s.Index
}
