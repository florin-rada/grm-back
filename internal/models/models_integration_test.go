//go:build integration

package models_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/offer"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/tracking"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestModels_RoundTrip(t *testing.T) {
	db := testutil.NewDB(t).Public

	u := testutil.User(t, db)
	var gu user.User
	require.NoError(t, db.First(&gu, u.ID).Error)
	require.Equal(t, u.Email, gu.Email)
	require.Nil(t, gu.KeycloakSub)

	tm := testutil.Team(t, db, u)
	var gm team.Member
	require.NoError(t, db.First(&gm, "team_id = ? AND user_id = ?", tm.ID, u.ID).Error)
	require.Equal(t, team.RoleOwner, gm.Role)

	contacted := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Minute)
	r := testutil.Runner(t, db, u, func(r *runner.Runner) {
		r.ContactedAt = &contacted
		r.Tags = []string{"docker", "linux"}
	})
	var gr runner.Runner
	require.NoError(t, db.First(&gr, r.ID).Error)
	require.NotNil(t, gr.ContactedAt)
	require.Equal(t, contacted, *gr.ContactedAt)
	require.Equal(t, time.UTC, gr.ContactedAt.Location())
	var tags []runner.Tag
	require.NoError(t, db.Where("runner_id = ?", r.ID).Find(&tags).Error)
	require.Len(t, tags, 2)

	testutil.Assign(t, db, tm, r, true)
	var ra team.RunnerAssignment
	require.NoError(t, db.First(&ra, "team_id = ? AND runner_id = ?", tm.ID, r.ID).Error)
	require.True(t, ra.IsShared)

	p := testutil.Project(t, db)
	pl := testutil.Pipeline(t, db, func(pl *pipeline.Pipeline) { pl.ProjectID = &p.ID })
	created := time.Now().UTC().Truncate(time.Millisecond).Add(-2 * time.Hour).Add(123 * time.Millisecond).Truncate(time.Millisecond)
	j := testutil.Job(t, db, r, func(j *job.Job) {
		j.CreatedAt = created
		j.ProjectID = &p.ID
		j.PipelineID = &pl.ID
	})
	var gj job.Job
	require.NoError(t, db.First(&gj, j.ID).Error)
	require.Nil(t, gj.StartedAt)
	require.Equal(t, created, gj.CreatedAt)
	require.Equal(t, time.UTC, gj.CreatedAt.Location())
	require.False(t, gj.SyncedAt.IsZero())

	var gp pipeline.Pipeline
	require.NoError(t, db.First(&gp, pl.ID).Error)
	require.Equal(t, p.ID, *gp.ProjectID)

	var o offer.Offer
	require.NoError(t, db.First(&o, "is_default_offer = ?", true).Error)
	require.Equal(t, "Free Tier", o.Name)
	require.NoError(t, db.Create(&offer.UserOffer{UserID: u.ID, OfferID: o.ID}).Error)
	var uo offer.UserOffer
	require.NoError(t, db.First(&uo, "user_id = ?", u.ID).Error)

	ts := time.Now().UTC().Truncate(time.Millisecond)
	ev := tracking.Event{UUID: "11111111-1111-1111-1111-111111111111", Action: tracking.Visit, Timestamp: ts}
	require.NoError(t, db.Create(&ev).Error)
	var gev tracking.Event
	require.NoError(t, db.First(&gev, ev.ID).Error)
	require.Equal(t, ts, gev.Timestamp)
	require.NoError(t, db.Create(&tracking.Visitor{UUID: ev.UUID, IP: "1.2.3.4"}).Error)
	var gv tracking.Visitor
	require.NoError(t, db.First(&gv, "uuid = ?", ev.UUID).Error)
}
