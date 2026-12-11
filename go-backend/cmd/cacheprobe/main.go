// Command cacheprobe measures reported prompt-cache hits and first-token latency
// on an explicitly configured OpenAI-compatible chat completions endpoint.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/justrag/go-backend/internal/ai"
)

func main() {
	if err := run(context.Background(), os.Getenv, os.Stdout, time.Now); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type sample struct {
	usage   ai.ChatUsage
	latency time.Duration
}

func run(ctx context.Context, getenv func(string) string, out io.Writer, now func() time.Time) error {
	base := strings.TrimSpace(getenv("CACHEPROBE_BASE_URL"))
	key := strings.TrimSpace(getenv("CACHEPROBE_API_KEY"))
	model := strings.TrimSpace(getenv("CACHEPROBE_MODEL"))
	if base == "" || key == "" || model == "" {
		return errors.New("set CACHEPROBE_BASE_URL, CACHEPROBE_API_KEY and CACHEPROBE_MODEL to run the probe")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("CACHEPROBE_BASE_URL must be an HTTP(S) API base URL without credentials, query or fragment")
	}
	client := ai.NewClient(base, key)
	for _, stream := range []bool{false, true} {
		mode := "completion"
		latencyLabel := "ttft=unavailable one_token_response"
		if stream {
			mode = "stream"
			latencyLabel = "ttft"
		}
		// Distinct first words keep one mode from warming the other's prefix.
		prefix := mode + "\n" + strings.Repeat("The library contains maps, journals and books.\n", 768)
		var requests [4]sample
		endings := [2]string{"Reply with A.", "Reply with B."}
		for i := range requests {
			if i == len(endings) {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Second):
				}
			}
			ending := endings[i%len(endings)]
			req := ai.ChatRequest{Model: model, MaxTokens: 1, Messages: []ai.ChatMessage{{Role: "user", Content: prefix + ending}}}
			s, err := measure(ctx, client, req, stream, now)
			if err != nil {
				return fmt.Errorf("%s request %d: %w", mode, i+1, err)
			}
			requests[i] = s
			fmt.Fprintf(out, "%s request=%d prompt_tokens=%d cached_tokens=%d %s=%s\n", mode, i+1, s.usage.PromptTokens, s.usage.CachedTokens(), latencyLabel, s.latency)
		}
		fmt.Fprintf(out, "%s: %s\n", mode, classify(requests))
	}
	return nil
}

func measure(ctx context.Context, client *ai.Client, req ai.ChatRequest, stream bool, now func() time.Time) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	start := now()
	var s sample
	if !stream {
		resp, err := client.ChatCompletion(ctx, &req)
		if err != nil {
			return s, requestError(err)
		}
		if len(resp.Choices) == 0 {
			return s, errors.New("provider returned no choice")
		}
		s.latency = now().Sub(start)
		s.usage = resp.Usage
		return s, nil
	}
	ch, err := client.StreamChatCompletion(ctx, req)
	if err != nil {
		return s, requestError(err)
	}
	var tokenSeen bool
	for c := range ch {
		if c.Err != nil {
			return s, requestError(c.Err)
		}
		if !tokenSeen && (c.Content != "" || c.ReasoningContent != "" || c.Reasoning != "") {
			s.latency = now().Sub(start)
			tokenSeen = true
		}
		if c.Usage != nil {
			s.usage = *c.Usage
		}
	}
	if !tokenSeen {
		return s, errors.New("provider returned no streamed token")
	}
	return s, nil
}

// Provider bodies and transport errors can echo credentials.
func requestError(err error) error {
	var apiErr *ai.APIError
	if errors.As(err, &apiErr) {
		return fmt.Errorf("provider returned HTTP %d", apiErr.StatusCode)
	}
	return errors.New("request failed before a complete response")
}

func classify(requests [4]sample) string {
	for _, s := range requests {
		if s.usage.CachedTokens() > 0 {
			return "caches and reports"
		}
	}
	cold := requests[0].latency
	for _, later := range requests[1:] {
		if later.latency <= cold/2 && cold-later.latency >= 100*time.Millisecond {
			return "caches but does not report (timing estimate)"
		}
	}
	return "does not cache (timing estimate)"
}
