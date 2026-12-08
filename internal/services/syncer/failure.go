package syncer

import (
	"net/http"

	"context"
	"errors"
	"golang.org/x/oauth2"
	"log/slog"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/gitlabx"
)

// Failure reasons passed to FailureReporter.RunnerSyncFailed.
const (
	ReasonNoSyncUser       = "no sync user"
	ReasonNoCredentials    = "no gitlab credentials"
	ReasonUnauthorized     = "gitlab unauthorized"
	ReasonRunnerNotFound   = "runner not found on gitlab"
	ReasonInstanceMismatch = "instance mismatch"
	ReasonGitlabError      = "gitlab error"
)

var (
	errRunnerNotFound   = errors.New("runner not found on gitlab")
	errInstanceMismatch = errors.New("client instance differs from the runner's instance")
)

// FailureReporter is told how each runner's sync ended. Phase 08 backs it with
// insights.
type FailureReporter interface {
	RunnerSyncFailed(ctx context.Context, runnerID uint64, reason string) error
	RunnerSyncSucceeded(ctx context.Context, runnerID uint64) error
}

// LogFailureReporter reports by logging only.
type LogFailureReporter struct{ Logger *slog.Logger }

func (l LogFailureReporter) logger() *slog.Logger {
	if l.Logger != nil {
		return l.Logger
	}
	return slog.Default()
}

// RunnerSyncFailed logs the failure at warn level.
func (l LogFailureReporter) RunnerSyncFailed(ctx context.Context, runnerID uint64, reason string) error {
	l.logger().WarnContext(ctx, "runner sync failed", "runner_id", runnerID, "reason", reason)
	return nil
}

// RunnerSyncSucceeded logs the success at debug level.
func (l LogFailureReporter) RunnerSyncSucceeded(ctx context.Context, runnerID uint64) error {
	l.logger().DebugContext(ctx, "runner sync succeeded", "runner_id", runnerID)
	return nil
}

// failureReason maps a sync error to one of the Reason constants.
func failureReason(err error) string {
	switch {
	case errors.Is(err, apperr.ErrNoGitlabCredentials):
		return ReasonNoCredentials
	case errors.Is(err, errInstanceMismatch):
		return ReasonInstanceMismatch
	case errors.Is(err, errRunnerNotFound):
		return ReasonRunnerNotFound
	case gitlabx.IsAuthError(err), refreshRejected(err):
		return ReasonUnauthorized
	default:
		return ReasonGitlabError
	}
}

// refreshRejected reports whether err is GitLab refusing an OAuth token
// refresh (revoked or expired refresh token): the user must log in again, so
// it is an authorization failure rather than a GitLab error.
func refreshRejected(err error) bool {
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) || re.Response == nil {
		return false
	}
	return re.Response.StatusCode == http.StatusBadRequest || re.Response.StatusCode == http.StatusUnauthorized
}
