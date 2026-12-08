//go:build integration

package reports_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/access"
	projectssvc "github.com/florin-rada/grm-back/internal/services/projects"
	"github.com/florin-rada/grm-back/internal/services/reports"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestService_RunnerForeignAndTags(t *testing.T) {
	db := testutil.NewDB(t)
	u, other := testutil.User(t, db.Public), testutil.User(t, db.Public)
	tm, tmOther := testutil.Team(t, db.Public, u), testutil.Team(t, db.Public, other)
	mine := testutil.Runner(t, db.Public, u, func(r *runner.Runner) { r.Tags = []string{"a", "b"} })
	foreign := testutil.Runner(t, db.Public, other)
	testutil.Assign(t, db.Public, tm, mine, false)
	testutil.Assign(t, db.Public, tmOther, foreign, false)
	now := time.Now().UTC()
	testutil.Job(t, db.Public, mine)
	testutil.Job(t, db.Public, foreign)

	acc := access.NewService(access.NewRepository(db.Public))
	repo := reports.NewRepository(db.Public)
	svc := reports.NewService(repo, acc, reports.NewScoper(acc, repo),
		projectssvc.NewService(projectssvc.NewRepository(db.Public), acc))
	f := report.Filter{From: now.Add(-24 * time.Hour), To: now.Add(time.Hour), Bucket: report.BucketDay}

	_, err := svc.Runner(context.Background(), u.ID, foreign.ID, f)
	require.ErrorIs(t, err, apperr.ErrNotFound)

	out, err := svc.Tags(context.Background(), u.ID, f)
	require.NoError(t, err)
	require.Len(t, out.ByTag, 2)
	require.Equal(t, "a", out.ByTag[0].Key)
	require.EqualValues(t, 1, out.ByTag[0].Stats.JobCount)
}
