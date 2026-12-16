// Command eval-docs drives the real web chat route over HTTP to measure
// whether answers about attached account statements contain the right
// amounts. For every case in cases.jsonl it uploads the file as a chat
// attachment, starts a new chat, sends the question and scores the streamed
// answer. The server must run with the topic's settings under test.
//
//	EVAL_TOKEN=<web JWT> eval-docs -base-url http://localhost:3000 \
//	    -kb-id <uuid> -cases ../eval/fixtures/docs-check/cases.jsonl -out run.jsonl
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Case struct {
	ID       string     `json:"id"`
	File     string     `json:"file"`
	Question string     `json:"question"`
	Expected []Expected `json:"expected"`
	Layout   string     `json:"layout"`
}

type Result struct {
	ID         string     `json:"id"`
	Layout     string     `json:"layout"`
	Answer     string     `json:"answer"`
	Hits       int        `json:"hits"`
	Total      int        `json:"total"`
	Missing    []Expected `json:"missing,omitempty"`
	Flagged    bool       `json:"flagged"`
	DurationMs int64      `json:"duration_ms"`
	Error      string     `json:"error,omitempty"`
}

type client struct {
	base, kbID, token string
	http              *http.Client
}

func main() {
	base := flag.String("base-url", "http://localhost:3000", "server base URL")
	kbID := flag.String("kb-id", "", "knowledge base (topic) id")
	casesPath := flag.String("cases", "", "cases.jsonl; file paths are relative to its directory")
	outPath := flag.String("out", "", "write one JSON result per case to this file")
	flag.Parse()
	token := os.Getenv("EVAL_TOKEN")
	if *kbID == "" || *casesPath == "" || token == "" {
		fmt.Fprintln(os.Stderr, "usage: EVAL_TOKEN=<web JWT> eval-docs -kb-id <uuid> -cases <cases.jsonl> [-base-url URL] [-out results.jsonl]")
		os.Exit(2)
	}
	cases, err := loadCases(*casesPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cases:", err)
		os.Exit(2)
	}
	c := &client{base: strings.TrimRight(*base, "/"), kbID: *kbID, token: token, http: &http.Client{Timeout: 10 * time.Minute}}
	dir := filepath.Dir(*casesPath)

	var results []Result
	for _, cs := range cases {
		r := c.runCase(cs, dir)
		fmt.Printf("%-16s %d/%d flagged=%-5v %6dms %s\n", r.ID, r.Hits, r.Total, r.Flagged, r.DurationMs, r.Error)
		results = append(results, r)
	}
	if *outPath != "" {
		if err := writeResults(*outPath, results); err != nil {
			fmt.Fprintln(os.Stderr, "out:", err)
			os.Exit(1)
		}
	}
	printSummary(results)
}

func loadCases(path string) ([]Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Case
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var cs Case
		if err := json.Unmarshal([]byte(line), &cs); err != nil {
			return nil, fmt.Errorf("line %q: %w", line, err)
		}
		out = append(out, cs)
	}
	return out, sc.Err()
}

func writeResults(path string, rs []Result) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	for _, r := range rs {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

func (c *client) runCase(cs Case, dir string) Result {
	r := Result{ID: cs.ID, Layout: cs.Layout, Total: len(cs.Expected)}
	start := time.Now()
	answer, err := c.ask(cs, dir)
	r.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		r.Error = err.Error()
		r.Missing = cs.Expected
		return r
	}
	s := scoreAnswer(answer, cs.Expected)
	r.Answer, r.Hits, r.Missing, r.Flagged = answer, s.Hits, s.Missing, s.Flagged
	return r
}

func (c *client) ask(cs Case, dir string) (string, error) {
	attID, err := c.upload(filepath.Join(dir, cs.File))
	if err != nil {
		return "", fmt.Errorf("upload: %w", err)
	}
	body, _ := json.Marshal(map[string]any{
		"message":       cs.Question,
		"attachmentIds": []string{attID},
		"language":      "de",
	})
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, fmt.Sprintf("%s/api/kb/%s/chat?stream=true", c.base, c.kbID), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return "", fmt.Errorf("chat: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return readStream(resp.Body)
}

// readStream collects the {"content": …} frames until [DONE]. An {"error": …}
// frame fails the case.
func readStream(r io.Reader) (string, error) {
	var sb strings.Builder
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			return sb.String(), nil
		}
		var f struct {
			Content string `json:"content"`
			Error   string `json:"error"`
		}
		if json.Unmarshal([]byte(data), &f) != nil {
			continue
		}
		if f.Error != "" {
			return sb.String(), errors.New("stream error: " + f.Error)
		}
		sb.WriteString(f.Content)
	}
	if err := sc.Err(); err != nil {
		return sb.String(), err
	}
	return sb.String(), errors.New("stream ended without [DONE]")
}

func (c *client) upload(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filepath.Base(path))
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(fw, f); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, fmt.Sprintf("%s/api/kb/%s/chat/attachments", c.base, c.kbID), &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &out); err != nil || out.ID == "" {
		return "", fmt.Errorf("no attachment id in %q", string(b))
	}
	return out.ID, nil
}

type bucket struct {
	n, allHit, unflaggedWrong, errors int
	durations                         []int64
}

func (b *bucket) add(r Result) {
	b.n++
	b.durations = append(b.durations, r.DurationMs)
	switch {
	case r.Error != "":
		b.errors++
	case r.Hits == r.Total:
		b.allHit++
	case !r.Flagged:
		b.unflaggedWrong++
	}
}

func (b *bucket) String() string {
	return fmt.Sprintf("cases=%d all-expected-hit=%d unflagged-wrong=%d errors=%d median=%dms", b.n, b.allHit, b.unflaggedWrong, b.errors, median(b.durations))
}

func median(d []int64) int64 {
	if len(d) == 0 {
		return 0
	}
	s := append([]int64(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func printSummary(rs []Result) {
	by := map[string]*bucket{}
	all := &bucket{}
	for _, r := range rs {
		l := r.Layout
		if l == "" {
			l = "unknown"
		}
		if by[l] == nil {
			by[l] = &bucket{}
		}
		by[l].add(r)
		all.add(r)
	}
	layouts := make([]string, 0, len(by))
	for l := range by {
		layouts = append(layouts, l)
	}
	sort.Strings(layouts)
	fmt.Println()
	for _, l := range layouts {
		fmt.Printf("%-8s %s\n", l, by[l])
	}
	fmt.Printf("%-8s %s\n", "overall", all)
}
