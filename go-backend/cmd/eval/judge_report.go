package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/justrag/go-backend/internal/ai"
	"github.com/justrag/go-backend/internal/config"
	"github.com/justrag/go-backend/internal/database"
	"github.com/justrag/go-backend/internal/eval"
)

// --judge-report / --judge-report-out: offline coverage judging of an
// existing report. For every question with ExpectedPoints and a stored
// Judge.Answer it sets Judge.Coverage and recomputes the aggregates. Nothing
// is searched or answered again. The summary prints counts only: question
// sets and answers are confidential.

// validateJudgeReportFlags checks that both paths were given, that no other
// mode was asked for, and that the output is not the input.
func validateJudgeReportFlags(in, out, golden, pairwiseA string) error {
	switch {
	case in == "":
		return fmt.Errorf("--judge-report-out given without --judge-report")
	case out == "":
		return fmt.Errorf("--judge-report requires --judge-report-out")
	case golden != "":
		return fmt.Errorf("--judge-report cannot be combined with --golden")
	case pairwiseA != "":
		return fmt.Errorf("--judge-report cannot be combined with --pairwise-a")
	case sameReportFile(in, out):
		return fmt.Errorf("--judge-report-out must not overwrite the input report")
	}
	return nil
}

// judgeReportResult counts what judgeReportAnswers did.
type judgeReportResult struct {
	WithPoints int // questions with expected points
	Judged     int // coverage set
	Failed     int // judge call failed (entry in JudgeErrors)
	NoAnswer   int // expected points but no stored answer
	NotJudged  int // cancelled run: in flight or not reached, coverage cleared
}

// judgeReportAnswers scores the stored answers of rep in place. A failed
// judge call keeps the answer, is recorded in JudgeErrors and the run goes
// on. Aggregates are recomputed with the report's own K.
func judgeReportAnswers(ctx context.Context, completer eval.Completer, rep *eval.Report) judgeReportResult {
	var res judgeReportResult
	judge := eval.NewJudge(completer)
	for i := range rep.Questions {
		qr := &rep.Questions[i]
		if len(qr.Question.ExpectedPoints) == 0 {
			continue
		}
		res.WithPoints++
		if qr.Judge == nil || qr.Judge.Answer == "" {
			res.NoAnswer++
			continue
		}
		if ctx.Err() != nil {
			// Cancelled: no more calls, and no score from the input stays.
			qr.Judge.Coverage = nil
			res.NotJudged++
			continue
		}
		c, warnings, err := judge.Coverage(ctx, qr.Question, qr.Judge.Answer)
		if ctx.Err() != nil && err != nil {
			qr.Judge.Coverage = nil // the call in flight when the run was cancelled
			res.NotJudged++
			continue
		}
		qr.Judge.JudgeWarnings = append(qr.Judge.JudgeWarnings, warnings...)
		if err != nil {
			qr.Judge.JudgeErrors = append(qr.Judge.JudgeErrors, fmt.Sprintf("coverage: %v", err))
			qr.Judge.Coverage = nil // a score from the input would feed the new mean
			res.Failed++
			continue
		}
		qr.Judge.Coverage = &c
		res.Judged++
	}
	rep.Aggregate = eval.Aggregate(rep.Questions, rep.K)
	rep.RouteAggregates = eval.AggregateByRoute(rep.Questions, rep.K)
	rep.OrchestratorAggregates = eval.AggregateByOrchestrator(rep.Questions, rep.K)
	rep.TurnKindAggregates = eval.AggregateByTurnKind(rep.Questions, rep.K)
	return res
}

// writeJudgeReportSummary prints counts and the mean, never question or
// answer text.
func writeJudgeReportSummary(w io.Writer, res judgeReportResult, rep *eval.Report, in, out, judgeModel string) error {
	model := judgeModel
	if model == "" {
		model = "(the default chat model)"
	}
	mean := "n/a"
	if rep.Aggregate.MeanCoverage != nil {
		mean = fmt.Sprintf("%.3f", *rep.Aggregate.MeanCoverage)
	}
	_, err := fmt.Fprintf(w, `Coverage judge over a stored report
  report        = %s
  written to    = %s
  judge model   = %s
  questions with expected points = %d
  judged                         = %d
  failed judge calls             = %d
  without an answer              = %d
  mean coverage                  = %s
`, in, out, model, res.WithPoints, res.Judged, res.Failed, res.NoAnswer, mean)
	if err == nil && res.NotJudged > 0 {
		_, err = fmt.Fprintf(w, "  not judged (run cancelled)     = %d\n", res.NotJudged)
	}
	return err
}

// writeReportJSON writes rep to path, readable by the owner only (also when
// path exists with a looser mode): the report holds the stored answers.
func writeReportJSON(path string, rep *eval.Report) error {
	var buf bytes.Buffer
	if err := eval.WriteJSONReport(&buf, *rep); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := eval.WritePrivateFile(path, buf.Bytes()); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// sameReportFile reports whether in and out name the same file: the same
// absolute path, or (when both exist) the same inode via a symlink or a
// hard link.
func sameReportFile(in, out string) bool {
	ai, e1 := filepath.Abs(in)
	ao, e2 := filepath.Abs(out)
	if e1 == nil && e2 == nil && ai == ao {
		return true
	}
	si, e1 := os.Stat(in)
	so, e2 := os.Stat(out)
	return e1 == nil && e2 == nil && os.SameFile(si, so)
}

// runJudgeReportMode is the entrypoint for --judge-report.
func runJudgeReportMode(in, out, judgeModel string, w io.Writer) error {
	if err := eval.CheckWritable(out); err != nil {
		return fmt.Errorf("--judge-report-out: %w", err)
	}
	rep, err := readReportFile(in)
	if err != nil {
		return err
	}
	kbID := pairwiseKBID(rep)
	if kbID == "" {
		return fmt.Errorf("the report carries no kb_id")
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config load: %w", err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	db, err := database.Connect(ctx, cfg.DB, cfg.VectorDB)
	if err != nil {
		return fmt.Errorf("database connect: %w", err)
	}
	defer db.Main.Close()
	if db.Vector != db.Main {
		defer db.Vector.Close()
	}

	completer := judgeCompleterAdapter{
		resolver:      ai.NewConfigResolver(ai.NewStore(db.Main)),
		kbID:          kbID,
		modelOverride: judgeModel,
	}
	res := judgeReportAnswers(ctx, completer, rep)
	if res.Failed > 0 {
		slog.Warn("judge-report: some judge calls failed", "failed", res.Failed)
	}
	if err := writeReportJSON(out, rep); err != nil {
		return err
	}
	if err := writeJudgeReportSummary(w, res, rep, in, out, judgeModel); err != nil {
		return err
	}
	// A cancelled run saved its partial report, but did not finish.
	return ctx.Err()
}
