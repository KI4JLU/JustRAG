// Package fetcher implements a tiered HTTP fetcher for JustRAG: a stdlib
// HTTP client with SSRF protection and readability extraction (Tier 1),
// and a headless browser fallback for JS-rendered sites (Tier 2, build tag
// "chromium").
//
// Build tag behavior: Tier 2 is compiled in only when the "chromium" build
// tag is set. Without the tag, browser.go is excluded and the stub in
// browser_stub.go takes its place — fetchTier2 then returns
// ErrUnsupportedMode at runtime (no graceful degradation inside the stub
// itself). Concretely, in a non-chromium build:
//   - ModeBrowser always fails with ErrUnsupportedMode.
//   - ModeHTTPOnly is unaffected and runs Tier 1 normally.
//   - ModeAuto runs Tier 1 first; if Tier 1 succeeds and shouldEscalate
//     is false, it returns that result. If escalation is attempted, the
//     Tier 2 stub fails immediately, and Fetch falls back to the Tier 1
//     result when Tier 1 had produced one. Only if both Tier 1 errored
//     and Tier 2 errored does the caller see a joined error. So ModeAuto
//     degrades gracefully to Tier 1 without chromium; an explicit Browser
//     mode does not.
//
// All outbound HTML/text fetches from crawl and websearch flow through
// this package — never construct an http.Client for HTML fetching
// elsewhere.
package fetcher
