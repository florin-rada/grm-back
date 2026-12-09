package insights

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/insight"
)

// DBFailureReporter records sync failures as sync_failure insights. It
// implements syncer.FailureReporter.
type DBFailureReporter struct {
	repo *Repository
	now  func() time.Time
	log  *slog.Logger
}

// NewDBFailureReporter returns a DBFailureReporter; a nil log uses slog.Default.
func NewDBFailureReporter(repo *Repository, now func() time.Time, log *slog.Logger) *DBFailureReporter {
	if log == nil {
		log = slog.Default()
	}
	return &DBFailureReporter{repo: repo, now: now, log: log}
}

func isFKViolation(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1452
}

// RunnerSyncFailed opens a critical sync_failure insight, or touches the open one.
func (d *DBFailureReporter) RunnerSyncFailed(ctx context.Context, runnerID uint64, reason string) error {
	now := d.now().UTC()
	desc := "Sync failed: " + reason
	details := map[string]any{"reason": reason}
	for attempt := 0; attempt < 2; attempt++ {
		cur, err := d.repo.OpenFor(ctx, runnerID, insight.TypeSyncFailure)
		if err != nil {
			return err
		}
		if cur != nil {
			return d.repo.Touch(ctx, cur.ID, now, details, insight.SeverityCritical, desc)
		}
		_, err = d.repo.Insert(ctx, insight.Insight{
			RunnerID: runnerID, Type: insight.TypeSyncFailure, Severity: insight.SeverityCritical,
			Description: desc, Details: details, DetectedAt: now, LastSeenAt: now,
		})
		switch {
		case err == nil:
			return nil
		case errors.Is(err, apperr.ErrConflict):
			continue // raced: touch the row that now exists
		case isFKViolation(err):
			d.log.Warn("runner gone, sync failure not recorded", "runner_id", runnerID)
			return nil
		default:
			return err
		}
	}
	return fmt.Errorf("record sync failure for runner %d: open insight kept conflicting", runnerID)
}

// RunnerSyncSucceeded auto-resolves the runner's open sync_failure, if any.
func (d *DBFailureReporter) RunnerSyncSucceeded(ctx context.Context, runnerID uint64) error {
	cur, err := d.repo.OpenFor(ctx, runnerID, insight.TypeSyncFailure)
	if err != nil || cur == nil {
		return err
	}
	_, err = d.repo.Resolve(ctx, cur.ID, d.now().UTC(), nil, insight.ResolutionAuto)
	return err
}
