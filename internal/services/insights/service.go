package insights

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/insight"
)

// Service runs the scheduled insight computation (ADR-0011).
type Service struct {
	repo  *Repository
	facts *FactsLoader
	th    config.Insights
	now   func() time.Time
	log   *slog.Logger
}

// NewService returns a Service; now supplies the clock.
func NewService(repo *Repository, facts *FactsLoader, th config.Insights, now func() time.Time, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{repo: repo, facts: facts, th: th, now: now, log: log}
}

// RunResult summarises one run.
type RunResult struct {
	Opened, Updated, AutoResolved, Snoozed int
	NewInsightIDs                          []uint64
}

// Run detects findings for every runner and applies the open, touch,
// auto-resolve and snooze lifecycle. A failure on one insight is logged and
// skipped; only loading the facts or the open set fails the run. Run never
// opens, touches or resolves sync_failure insights.
func (s *Service) Run(ctx context.Context) (RunResult, error) {
	now := s.now().UTC()
	var res RunResult
	facts, err := s.facts.Load(ctx, now, s.th)
	if err != nil {
		return res, fmt.Errorf("load facts: %w", err)
	}
	open, err := s.repo.Open(ctx)
	if err != nil {
		return res, fmt.Errorf("load open insights: %w", err)
	}
	manual, err := s.repo.LastManualResolve(ctx)
	if err != nil {
		return res, fmt.Errorf("load manual resolutions: %w", err)
	}
	openBy := make(map[RunnerType]insight.Insight, len(open))
	for _, in := range open {
		openBy[RunnerType{RunnerID: in.RunnerID, Type: in.Type}] = in
	}

	seen := map[RunnerType]struct{}{}
	for _, f := range facts {
		for _, fd := range Detect(f, s.th, now) {
			if fd.Type == insight.TypeSyncFailure {
				continue
			}
			key := RunnerType{RunnerID: f.Runner.ID, Type: fd.Type}
			seen[key] = struct{}{}
			lg := s.log.With("runner_id", key.RunnerID, "type", string(key.Type))

			if cur, ok := openBy[key]; ok {
				s.touch(ctx, lg, cur.ID, now, fd, &res)
				continue
			}
			if at, ok := manual[key]; ok && now.Sub(at) < s.th.ManualResolveSnooze {
				res.Snoozed++
				continue
			}
			id, err := s.repo.Insert(ctx, insight.Insight{
				RunnerID: key.RunnerID, Type: fd.Type, Severity: fd.Severity,
				Description: fd.Description, Details: insight.JSONMap(fd.Details),
				DetectedAt: now, LastSeenAt: now,
			})
			switch {
			case errors.Is(err, apperr.ErrConflict):
				// Raced with another writer: an open row exists now.
				lg.Info("insight opened concurrently, updating instead")
				cur, gerr := s.repo.OpenFor(ctx, key.RunnerID, key.Type)
				if gerr != nil || cur == nil {
					lg.Warn("could not load concurrently opened insight", "error", gerr)
					continue
				}
				s.touch(ctx, lg, cur.ID, now, fd, &res)
			case err != nil:
				lg.Error("insert insight failed", "error", database.RedactError(err))
			default:
				res.Opened++
				res.NewInsightIDs = append(res.NewInsightIDs, id)
			}
		}
	}

	for key, in := range openBy {
		if key.Type == insight.TypeSyncFailure {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		ok, err := s.repo.Resolve(ctx, in.ID, now, nil, insight.ResolutionAuto)
		if err != nil {
			s.log.Error("auto-resolve insight failed", "runner_id", key.RunnerID, "type", string(key.Type), "error", database.RedactError(err))
			continue
		}
		if ok {
			res.AutoResolved++
		}
	}
	return res, nil
}

func (s *Service) touch(ctx context.Context, lg *slog.Logger, id uint64, now time.Time, f Finding, res *RunResult) {
	if err := s.repo.Touch(ctx, id, now, f.Details, f.Severity, f.Description); err != nil {
		lg.Error("touch insight failed", "insight_id", id, "error", database.RedactError(err))
		return
	}
	res.Updated++
}
