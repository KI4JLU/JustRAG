package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/justrag/go-backend/internal/eval"
)

// fakeJudgeCompleter answers per question: the user prompt carries the
// question text, so the reply is chosen by a marker in it.
type fakeJudgeCompleter struct {
	mu      sync.Mutex
	calls   int
	replies map[string]string // marker in prompt -> reply
	fail    map[string]bool   // marker in prompt -> transport error
}

func (f *fakeJudgeCompleter) Complete(_ context.Context, prompt, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	for m := range f.fail {
		if strings.Contains(prompt, m) {
			return "", errors.New("transport down")
		}
	}
	for m, r := range f.replies {
		if strings.Contains(prompt, m) {
			return r, nil
		}
	}
	return "", errors.New("unscripted prompt")
}

func ptr(f float64) *float64 { return &f }

func judgeReportFixture() *eval.Report {
	return &eval.Report{
		K: 5,
		Questions: []eval.QuestionReport{
			{
				Question:  eval.Question{ID: "A", Question: "alpha question", Language: "en", ExpectedPoints: []string{"p1", "p2", "p3", "p4"}},
				Judge:     &eval.JudgeMetrics{Answer: "answer A", Faithfulness: ptr(0.9)},
				LatencyMs: 42,
			},
			{
				Question: eval.Question{ID: "B", Question: "beta question", Language: "en"},
				Judge:    &eval.JudgeMetrics{Answer: "answer B"},
			},
			{
				Question: eval.Question{ID: "C", Question: "gamma question", Language: "en", ExpectedPoints: []string{"p1"}},
				Judge:    &eval.JudgeMetrics{Answer: "answer C"},
			},
			{
				Question: eval.Question{ID: "D", Question: "delta question", Language: "en", ExpectedPoints: []string{"p1"}},
				Judge:    &eval.JudgeMetrics{},
			},
		},
	}
}

func TestJudgeReportSetsCoverageOnly(t *testing.T) {
	rep := judgeReportFixture()
	fc := &fakeJudgeCompleter{
		replies: map[string]string{"alpha question": `{"covered":[true,true,false,false]}`},
		fail:    map[string]bool{"gamma question": true},
	}
	res := judgeReportAnswers(context.Background(), fc, rep)

	a := rep.Questions[0]
	if a.Judge.Coverage == nil || *a.Judge.Coverage != 0.5 {
		t.Fatalf("coverage of A = %v, want 0.5", a.Judge.Coverage)
	}
	if a.Judge.Answer != "answer A" || a.Judge.Faithfulness == nil || *a.Judge.Faithfulness != 0.9 || a.LatencyMs != 42 {
		t.Errorf("other fields of A changed: %+v", a)
	}
	if rep.Questions[1].Judge.Coverage != nil {
		t.Error("question without points got a coverage")
	}
	if fc.calls != 2 { // A and C; B has no points, D has no answer
		t.Errorf("judge calls = %d, want 2", fc.calls)
	}
	if res.WithPoints != 3 || res.Judged != 1 || res.Failed != 1 || res.NoAnswer != 1 {
		t.Errorf("result = %+v", res)
	}
	if rep.Aggregate.MeanCoverage == nil || *rep.Aggregate.MeanCoverage != 0.5 || rep.Aggregate.CoverageN != 1 {
		t.Errorf("aggregate not recomputed: %+v", rep.Aggregate)
	}
}

func TestJudgeReportKeepsErrors(t *testing.T) {
	rep := judgeReportFixture()
	fc := &fakeJudgeCompleter{
		replies: map[string]string{"alpha question": `{"covered":[true,true,true,true]}`},
		fail:    map[string]bool{"gamma question": true},
	}
	judgeReportAnswers(context.Background(), fc, rep)

	c := rep.Questions[2].Judge
	if c.Answer != "answer C" {
		t.Errorf("answer lost: %q", c.Answer)
	}
	if c.Coverage != nil {
		t.Error("failed call must not set a coverage")
	}
	if len(c.JudgeErrors) != 1 || !strings.Contains(c.JudgeErrors[0], "coverage") {
		t.Errorf("JudgeErrors = %v", c.JudgeErrors)
	}
	// The run went on past the failure: A is judged.
	if rep.Questions[0].Judge.Coverage == nil || *rep.Questions[0].Judge.Coverage != 1 {
		t.Error("run did not continue after a failed call")
	}
}

func TestJudgeReportStoresWarnings(t *testing.T) {
	rep := judgeReportFixture()
	fc := &fakeJudgeCompleter{replies: map[string]string{
		"alpha question": `{"covered":[true,true]}`, // too short: padded with a warning
		"gamma question": `{"covered":[true]}`,
	}}
	judgeReportAnswers(context.Background(), fc, rep)
	if len(rep.Questions[0].Judge.JudgeWarnings) == 0 {
		t.Error("alignment warning not stored")
	}
	if len(rep.Questions[2].Judge.JudgeWarnings) != 0 {
		t.Errorf("unexpected warnings: %v", rep.Questions[2].Judge.JudgeWarnings)
	}
}

func TestJudgeReportSummaryHasNoText(t *testing.T) {
	rep := judgeReportFixture()
	fc := &fakeJudgeCompleter{
		replies: map[string]string{"alpha question": `{"covered":[true,true,false,false]}`},
		fail:    map[string]bool{"gamma question": true},
	}
	res := judgeReportAnswers(context.Background(), fc, rep)
	var buf bytes.Buffer
	if err := writeJudgeReportSummary(&buf, res, rep, "in.json", "out.json", ""); err != nil {
		t.Fatal(err)
	}
	s := buf.String()
	for _, bad := range []string{"alpha", "answer A", "p1"} {
		if strings.Contains(s, bad) {
			t.Errorf("summary leaks %q:\n%s", bad, s)
		}
	}
	for _, want := range []string{"0.500", "failed"} {
		if !strings.Contains(s, want) {
			t.Errorf("summary lacks %q:\n%s", want, s)
		}
	}
}

func TestValidateJudgeReportFlags(t *testing.T) {
	cases := []struct {
		name                      string
		in, out, golden, pairwise string
		wantErr                   string
	}{
		{"ok", "r.json", "o.json", "", "", ""},
		{"no out", "r.json", "", "", "", "--judge-report-out"},
		{"out alone", "", "o.json", "", "", "--judge-report"},
		{"with golden", "r.json", "o.json", "g.jsonl", "", "--golden"},
		{"with pairwise", "r.json", "o.json", "", "a.json", "--pairwise-a"},
		{"overwrite", "r.json", "r.json", "", "", "overwrite"},
		{"overwrite via path", "./r.json", "r.json", "", "", "overwrite"},
	}
	for _, tc := range cases {
		err := validateJudgeReportFlags(tc.in, tc.out, tc.golden, tc.pairwise)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%s: unexpected %v", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestJudgeReportClearsStaleCoverageOnFailure(t *testing.T) {
	rep := judgeReportFixture()
	rep.Questions[2].Judge.Coverage = ptr(1)
	fc := &fakeJudgeCompleter{
		replies: map[string]string{"alpha question": `{"covered":[true,true,true,true]}`},
		fail:    map[string]bool{"gamma question": true},
	}
	judgeReportAnswers(context.Background(), fc, rep)
	if rep.Questions[2].Judge.Coverage != nil {
		t.Error("stale coverage survived a failed judge call")
	}
	if rep.Questions[2].Judge.Answer != "answer C" {
		t.Error("answer lost")
	}
	if m := rep.Aggregate.MeanCoverage; m == nil || *m != 1 {
		t.Errorf("mean = %v, want only A's score", m)
	}
}

// cancelOnCall cancels the run during its n-th call. With fail the call
// returns the context error (it was in flight); else it still answers.
type cancelOnCall struct {
	inner  *fakeJudgeCompleter
	cancel context.CancelFunc
	n      int
	fail   bool
	seen   int
}

func (c *cancelOnCall) Complete(ctx context.Context, prompt, sys string) (string, error) {
	c.seen++
	if c.seen == c.n {
		c.cancel()
		if c.fail {
			return "", ctx.Err()
		}
	}
	return c.inner.Complete(ctx, prompt, sys)
}

// A cancelled run keeps no old score: the question in flight and every one
// not reached lose their stored coverage, and none of them is an error.
func TestJudgeReportCancelledClearsUnjudgedCoverage(t *testing.T) {
	for _, fail := range []bool{false, true} {
		rep := judgeReportFixture()
		rep.Questions[0].Judge.Coverage = ptr(0.5) // A, judged first
		rep.Questions[2].Judge.Coverage = ptr(1)   // C, not reached
		ctx, cancel := context.WithCancel(context.Background())
		fc := &cancelOnCall{
			inner:  &fakeJudgeCompleter{replies: map[string]string{"alpha question": `{"covered":[true,true,true,true]}`}},
			cancel: cancel, n: 1, fail: fail,
		}
		res := judgeReportAnswers(ctx, fc, rep)
		wantJudged, wantNot := 1, 1 // C
		if fail {
			wantJudged, wantNot = 0, 2 // A was in flight
		}
		if res.Judged != wantJudged || res.NotJudged != wantNot || res.Failed != 0 {
			t.Errorf("fail %v: res = %+v, want %d judged, %d not judged, 0 failed", fail, res, wantJudged, wantNot)
		}
		for _, i := range []int{0, 2} {
			q := rep.Questions[i].Judge
			if len(q.JudgeErrors) != 0 {
				t.Errorf("fail %v: question %d has errors %v", fail, i, q.JudgeErrors)
			}
			if (q.Coverage != nil) != (i == 0 && !fail) {
				t.Errorf("fail %v: question %d coverage = %v", fail, i, q.Coverage)
			}
		}
		if m := rep.Aggregate.MeanCoverage; fail == (m != nil) || (m != nil && *m != 1) {
			t.Errorf("fail %v: mean = %v", fail, m)
		}
	}
}

func TestValidateJudgeReportFlagsAliases(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "r.json")
	if err := os.WriteFile(in, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	sym := filepath.Join(dir, "sym.json")
	if err := os.Symlink(in, sym); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(dir, "hard.json")
	if err := os.Link(in, hard); err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"absolute": in, "symlink": sym, "hardlink": hard} {
		if err := validateJudgeReportFlags(in, out, "", ""); err == nil {
			t.Errorf("%s alias accepted", name)
		}
	}
	if err := validateJudgeReportFlags(in, filepath.Join(dir, "new.json"), "", ""); err != nil {
		t.Errorf("distinct output refused: %v", err)
	}
}

func TestWriteReportJSONTightensExistingMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "o.json")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeReportJSON(p, judgeReportFixture()); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
}
