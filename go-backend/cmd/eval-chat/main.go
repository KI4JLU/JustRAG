// Command eval-chat asks the questions of a golden set through the real web
// chat route and writes the answers as an eval.Report that cmd/eval
// (--pairwise-a/-b) can read. It measures the server as it is and changes no
// setting. A row with `turns` is one chat: every turn carries the chatId and
// the answer id of the turn before.
//
//	EVAL_TOKEN=<web JWT> eval-chat -golden set.jsonl -out report.json \
//	    [-base-url http://localhost:3000] [-kb-id <uuid>] [-parallel 1]
//
// The question sets are confidential: nothing of a question or an answer is
// printed, only ids, durations and counts.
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
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/justrag/go-backend/internal/chat"
	"github.com/justrag/go-backend/internal/eval"
)

// minK is the smallest k of the written report; metrics are taken over every
// cited file, so k grows when one answer cites more.
const minK = 10

var (
	errUnauthorized = errors.New("token expired")
	errNoDone       = errors.New("stream ended without [DONE]")
	errEmptyAnswer  = errors.New("empty answer")
	errNoIDs        = errors.New("turn ended without chatId or aiMessageId")
)

// turnResult is what one streamed turn delivered.
type turnResult struct {
	Answer, ChatID, AnswerID string
	// Cited are the files of the sources the answer cites, in order of first
	// use.
	Cited   []eval.RetrievedChunk
	TotalMs int64
	// AgentAnswered: the topic agent took the question (its start step came).
	// ToolCalls are the tools it called from then on.
	AgentAnswered bool
	ToolCalls     int
}

// questionResult is the report of one question with what the report has no
// field for. eval.QuestionReport.Agent is none: cmd/eval averages the number
// of model calls over every question that carries one, and the stream does not
// say how many there were.
type questionResult struct {
	eval.QuestionReport
	agentAnswered bool
	toolCalls     int
}

type client struct {
	base, token string
	http        *http.Client
}

type wireSource struct {
	Index      int     `json:"index"`
	FileName   string  `json:"fileName"`
	FileID     string  `json:"fileId"`
	UserFileID string  `json:"userFileId"`
	Score      float64 `json:"score"`
}

func (s wireSource) chunk() eval.RetrievedChunk {
	id := s.FileID
	if id == "" {
		id = s.UserFileID
	}
	return eval.RetrievedChunk{FileID: id, FileName: s.FileName, Score: s.Score}
}

// readTurn reads one SSE chat response up to [DONE]. The last sources frame
// is the one the citation numbers refer to (the topic agent adds the sources
// it cited from after the opening frame). A replaceText frame and a refined
// answer replace the text collected so far. On an error frame it returns what
// it has together with the error.
func readTurn(r io.Reader, start time.Time) (turnResult, error) {
	var (
		res     turnResult
		sb      strings.Builder
		sources []wireSource
	)
	finish := func() {
		res.Answer = sb.String()
		res.TotalMs = time.Since(start).Milliseconds()
		res.Cited = citedFiles(res.Answer, sources)
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 32<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			finish()
			if strings.TrimSpace(res.Answer) == "" {
				return res, errEmptyAnswer
			}
			return res, nil
		}
		var f struct {
			Content         *string         `json:"content"`
			ReplaceText     *string         `json:"replaceText"`
			RefinedAnswer   *string         `json:"refinedAnswer"`
			Sources         json.RawMessage `json:"sources"`
			ChatID          string          `json:"chatId"`
			AIMessageID     string          `json:"aiMessageId"`
			Error           string          `json:"error"`
			AgentTrajectory *struct {
				Decision    string `json:"decision"`
				Reason      string `json:"reason"`
				RefinedText string `json:"refined_text"`
			} `json:"agentTrajectory"`
		}
		if json.Unmarshal([]byte(data), &f) != nil {
			continue
		}
		if f.Error != "" {
			finish()
			return res, errors.New("stream error: " + f.Error)
		}
		if f.ChatID != "" {
			res.ChatID = f.ChatID
		}
		if f.AIMessageID != "" {
			res.AnswerID = f.AIMessageID
		}
		if len(f.Sources) > 0 {
			var ss []wireSource
			if json.Unmarshal(f.Sources, &ss) == nil {
				sources = ss
			}
		}
		if f.AgentTrajectory != nil {
			switch step := f.AgentTrajectory; step.Decision {
			case "agent_dispatch": // the Supervisor's decision, too
				res.AgentAnswered = res.AgentAnswered || chat.IsAgentQuestionStart(step.Reason)
			case "agent_tool_call": // the normal chat's tools send it, too
				if res.AgentAnswered && step.Reason != chat.TopicAgentFilesReason {
					res.ToolCalls++
				}
			}
			if t := f.AgentTrajectory.RefinedText; t != "" {
				sb.Reset()
				sb.WriteString(t)
			}
		}
		switch {
		case f.ReplaceText != nil:
			sb.Reset()
			sb.WriteString(*f.ReplaceText)
		case f.RefinedAnswer != nil:
			sb.Reset()
			sb.WriteString(*f.RefinedAnswer)
		case f.Content != nil:
			sb.WriteString(*f.Content)
		}
	}
	finish()
	if err := sc.Err(); err != nil {
		return res, err
	}
	return res, errNoDone
}

// citedFiles maps the citation numbers of the answer to the files of the
// sources (sources[].index), one entry per file in order of first use.
func citedFiles(answer string, sources []wireSource) (cited []eval.RetrievedChunk) {
	byIndex := make(map[int]wireSource, len(sources))
	for _, s := range sources {
		byIndex[s.Index] = s
	}
	seen := map[string]bool{}
	for _, span := range chat.ExtractCitationSpans(answer) {
		for _, n := range span.Numbers {
			s, ok := byIndex[n]
			if !ok {
				continue
			}
			c := s.chunk()
			if k := fileKey(c); !seen[k] {
				seen[k] = true
				cited = append(cited, c)
			}
		}
	}
	return cited
}

func fileKey(c eval.RetrievedChunk) string {
	if c.FileID != "" {
		return "id:" + c.FileID
	}
	return "name:" + c.FileName
}

// askTurn sends one question and reads the answer. A 401 is errUnauthorized.
func (c *client) askTurn(ctx context.Context, kbID, question, lang, chatID, parentID string) (turnResult, error) {
	body := map[string]any{"message": question, "language": lang}
	if chatID != "" {
		body["chatId"] = chatID
		body["parentMessageId"] = parentID
	}
	b, _ := json.Marshal(body)
	u := fmt.Sprintf("%s/api/kb/%s/chat?stream=true", c.base, url.PathEscape(kbID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return turnResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	start := time.Now()
	resp, err := c.http.Do(req)
	if err != nil {
		return turnResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return turnResult{}, errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return turnResult{}, fmt.Errorf("chat: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	res, err := readTurn(resp.Body, start)
	if err == nil && (res.ChatID == "" || res.AnswerID == "") {
		// The next turn would silently start a new chat or lose its history.
		err = errNoIDs
	}
	return res, err
}

// runConversation asks the turns of one golden row in order, in one chat. It
// returns the reports of the turns that ran; a failed turn ends the
// conversation and the turns after it get "earlier turn failed". unauthorized
// reports a 401, which ends the conversation without the later turns.
func (c *client) runConversation(ctx context.Context, qs []eval.Question, kbOverride string, logf func(string, ...any)) (reps []questionResult, unauthorized bool) {
	var chatID, parentID string
	failed := false
	for _, q := range qs {
		if kbOverride != "" {
			q.KbID = kbOverride
		}
		qr := questionResult{QuestionReport: eval.QuestionReport{Question: q}}
		if failed {
			qr.Error = "earlier turn failed"
			reps = append(reps, qr)
			continue
		}
		if ctx.Err() != nil {
			return reps, false
		}
		res, err := c.askTurn(ctx, q.KbID, q.Question, q.Language, chatID, parentID)
		if err != nil {
			if errors.Is(err, errUnauthorized) {
				qr.Error = err.Error()
				return append(reps, qr), true
			}
			if ctx.Err() != nil {
				return reps, false // cancelled by a 401 elsewhere, not a result
			}
			failed = true
			qr.Error = err.Error()
			qr.LatencyMs = res.TotalMs
			logf("%-24s error\n", q.ID)
			reps = append(reps, qr)
			continue
		}
		chatID, parentID = res.ChatID, res.AnswerID
		fillReport(&qr, res)
		agent := ""
		if qr.agentAnswered {
			agent = fmt.Sprintf(" agent, %d tool calls", qr.toolCalls)
		}
		logf("%-24s %6.1fs cited %d/%d%s\n", q.ID, float64(res.TotalMs)/1000, matched(qr.QuestionReport), expectedCount(q), agent)
		reps = append(reps, qr)
	}
	return reps, false
}

func expectedCount(q eval.Question) int { return len(q.MustCiteFileIDs) + len(q.MustCiteFileNames) }

// matched is the number of expected sources the answer cited.
func matched(qr eval.QuestionReport) int {
	return int(qr.Metrics.RecallAtK*float64(expectedCount(qr.Question)) + 0.5)
}

func fillReport(qr *questionResult, res turnResult) {
	k := max(minK, len(res.Cited))
	qr.Retrieved = res.Cited
	qr.Metrics = eval.ScoreChunks(qr.Question, res.Cited, k)
	qr.LatencyMs = res.TotalMs
	qr.Judge = &eval.JudgeMetrics{Answer: res.Answer}
	qr.agentAnswered, qr.toolCalls = res.AgentAnswered, res.ToolCalls
}

// run asks every row of the golden set. A row with turns is one conversation;
// conversations run up to parallel at a time, never the turns of one. The
// reports keep the order of the golden set. On a 401 the run stops at once
// and returns what is done together with errUnauthorized.
func run(ctx context.Context, c *client, rows []eval.Question, kbOverride string, parallel int) ([]questionResult, error) {
	if parallel < 1 {
		parallel = 1
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	out := make([][]questionResult, len(rows))
	var (
		outMu, logMu sync.Mutex
		stopped      bool
		wg           sync.WaitGroup
	)
	logf := func(f string, a ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Printf(f, a...)
	}
	jobs := make(chan int)
	for w := 0; w < parallel; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				reps, unauth := c.runConversation(ctx, eval.ExpandTurns([]eval.Question{rows[i]}), kbOverride, logf)
				outMu.Lock()
				out[i] = reps
				if unauth {
					stopped = true
					cancel()
				}
				outMu.Unlock()
			}
		}()
	}
feed:
	for i := range rows {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	var all []questionResult
	for _, reps := range out {
		all = append(all, reps...)
	}
	if stopped {
		return all, errUnauthorized
	}
	return all, ctx.Err()
}

// buildReport assembles the report the way cmd/eval does for its own runs.
func buildReport(goldenPath string, results []questionResult) eval.Report {
	var reps []eval.QuestionReport
	for _, r := range results {
		reps = append(reps, r.QuestionReport)
	}
	k := minK
	for _, r := range reps {
		k = max(k, len(r.Retrieved))
	}
	rep := eval.Report{
		GeneratedAt: time.Now().UTC(),
		GoldenPath:  goldenPath,
		K:           k,
		Questions:   reps,
	}
	for _, r := range reps {
		if r.Error != "" {
			rep.Errors++
		}
	}
	rep.Aggregate = eval.Aggregate(reps, k)
	rep.RouteAggregates = eval.AggregateByRoute(reps, k)
	rep.TurnKindAggregates = eval.AggregateByTurnKind(reps, k)
	return rep
}

func writeReport(path, goldenPath string, reps []questionResult) error {
	b, err := json.MarshalIndent(buildReport(goldenPath, reps), "", "  ")
	if err != nil {
		return err
	}
	return eval.WritePrivateFile(path, b)
}

// summarize prints how many questions failed and how many the topic agent
// answered (0 means that its switch did not take effect). When answers came
// back but none cited anything it warns: a token whose user may not see
// citations gets the markers stripped by the server and scores 0 across the
// run.
func summarize(w io.Writer, reps []questionResult) {
	failed, answered, cited, agent, toolCalls := 0, 0, 0, 0, 0
	for _, r := range reps {
		switch {
		case r.Error != "":
			failed++
		default:
			answered++
			cited += len(r.Retrieved)
			toolCalls += r.toolCalls
			if r.agentAnswered {
				agent++
			}
		}
	}
	fmt.Fprintf(w, "%d questions written, %d of %d failed\n", len(reps), failed, len(reps))
	fmt.Fprintf(w, "agent answered %d of %d, %d tool calls\n", agent, len(reps), toolCalls)
	if answered > 0 && cited == 0 {
		fmt.Fprintln(w, "warning: no answer cited a source; check that the token's user may see citations (seeCitations)")
	}
}

func main() {
	golden := flag.String("golden", "", "golden set (JSONL)")
	base := flag.String("base-url", "http://localhost:3000", "server base URL")
	kbID := flag.String("kb-id", "", "knowledge base for every question; empty = each question's own kb_id")
	parallel := flag.Int("parallel", 1, "conversations in parallel (turns of one conversation never are)")
	out := flag.String("out", "", "report file (eval.Report JSON)")
	flag.Parse()
	token := os.Getenv("EVAL_TOKEN")
	if *golden == "" || *out == "" || token == "" {
		fmt.Fprintln(os.Stderr, "usage: EVAL_TOKEN=<web JWT> eval-chat -golden <set.jsonl> -out <report.json> [-base-url URL] [-kb-id UUID] [-parallel N]")
		os.Exit(2)
	}
	rows, err := eval.LoadGoldenSet(*golden)
	if err != nil {
		fmt.Fprintln(os.Stderr, "golden:", err)
		os.Exit(2)
	}
	// A finished run must not be lost to an output that cannot be written.
	if err := eval.CheckWritable(*out); err != nil {
		fmt.Fprintln(os.Stderr, "out:", err)
		os.Exit(2)
	}
	c := &client{base: strings.TrimRight(*base, "/"), token: token, http: &http.Client{Timeout: 25 * time.Minute}}
	reps, runErr := run(context.Background(), c, rows, *kbID, *parallel)
	if err := writeReport(*out, *golden, reps); err != nil {
		fmt.Fprintln(os.Stderr, "out:", err)
		os.Exit(1)
	}
	summarize(os.Stdout, reps)
	if runErr != nil {
		fmt.Fprintln(os.Stderr, runErr)
		os.Exit(1)
	}
}
