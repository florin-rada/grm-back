//go:build integration

package teams_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/offer"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/teams"
	"github.com/florin-rada/grm-back/internal/testutil"
)

// visibleRunner returns a runner that actor can see through a team of their own (shared).
func visibleRunner(t *testing.T, db *gorm.DB, actor user.User) runner.Runner {
	t.Helper()
	c := testutil.Team(t, db, actor)
	r := testutil.Runner(t, db, actor)
	testutil.Assign(t, db, c, r, true)
	return r
}

func count(t *testing.T, db *gorm.DB, model any, where string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.Model(model).Where(where, args...).Count(&n).Error)
	return n
}

func TestAssignRunner_SharedToTwoTeams(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	a, b := testutil.Team(t, db, u), testutil.Team(t, db, u)
	r := visibleRunner(t, db, u)
	s := newSvc(db)
	ctx := context.Background()
	require.NoError(t, s.AssignRunner(ctx, nil, u.ID, a.ID, r.ID, true))
	require.NoError(t, s.AssignRunner(ctx, nil, u.ID, b.ID, r.ID, true))
	require.EqualValues(t, 3, count(t, db, &team.RunnerAssignment{}, "runner_id = ?", r.ID))
	require.ErrorIs(t, s.AssignRunner(ctx, nil, u.ID, a.ID, r.ID, true), apperr.ErrConflict)
}

func TestAssignRunner_ExclusiveBlocksOthers(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	a, b := testutil.Team(t, db, u), testutil.Team(t, db, u)
	r := testutil.Runner(t, db, u)
	testutil.Assign(t, db, a, r, false)
	err := newSvc(db).AssignRunner(context.Background(), nil, u.ID, b.ID, r.ID, true)
	require.ErrorIs(t, err, apperr.ErrConflict)
	require.Contains(t, err.Error(), "exclusive")
}

func TestAssignRunner_ExclusiveRequestWhenAlreadyShared409(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	a := testutil.Team(t, db, u)
	r := visibleRunner(t, db, u)
	err := newSvc(db).AssignRunner(context.Background(), nil, u.ID, a.ID, r.ID, false)
	require.ErrorIs(t, err, apperr.ErrConflict)
}

func setMaxRunners(t *testing.T, db *gorm.DB, u user.User, n int) {
	t.Helper()
	o := offer.Offer{Name: "cap", MaxRunners: n, Currency: "EUR"}
	require.NoError(t, db.Create(&o).Error)
	require.NoError(t, db.Create(&offer.UserOffer{UserID: u.ID, OfferID: o.ID}).Error)
}

func TestAssignRunner_CapReached409(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	setMaxRunners(t, db, u, 1)
	a := testutil.Team(t, db, u)
	r1, r2 := testutil.Runner(t, db, u), testutil.Runner(t, db, u)
	s := newSvc(db)
	ctx := context.Background()
	require.NoError(t, s.AssignRunnerWith(ctx, nil, u.ID, a.ID, r1.ID, false, skipAccess))
	err := s.AssignRunnerWith(ctx, nil, u.ID, a.ID, r2.ID, false, skipAccess)
	require.ErrorIs(t, err, apperr.ErrConflict)
	require.Contains(t, err.Error(), "limit")
}

var skipAccess = teams.AssignOptions{SkipRunnerAccessCheck: true}

// Registration's skip applies only to a runner no team has yet: a stranger
// who can read an instance runner on GitLab must not attach one another team
// already registered, shared or not.
func TestAssignRunner_SkipAccessOnlyForUnassignedRunner(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, stranger := testutil.User(t, db), testutil.User(t, db)
	theirs := testutil.Team(t, db, owner)
	mine := testutil.Team(t, db, stranger)
	r := testutil.Runner(t, db, owner)
	testutil.Assign(t, db, theirs, r, true)
	s := newSvc(db)
	ctx := context.Background()
	err := s.AssignRunnerWith(ctx, nil, stranger.ID, mine.ID, r.ID, true, skipAccess)
	require.ErrorIs(t, err, apperr.ErrNotFound)
	require.EqualValues(t, 1, count(t, db, &team.RunnerAssignment{}, "runner_id = ?", r.ID))

	fresh := testutil.Runner(t, db, owner)
	require.NoError(t, s.AssignRunnerWith(ctx, nil, stranger.ID, mine.ID, fresh.ID, true, skipAccess))
}

// race runs both calls at the same time and returns their errors.
func race(f1, f2 func() error) (error, error) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	var e1, e2 error
	wg.Add(2)
	go func() { defer wg.Done(); <-start; e1 = f1() }()
	go func() { defer wg.Done(); <-start; e2 = f2() }()
	close(start)
	wg.Wait()
	return e1, e2
}

func exactlyOneConflict(t *testing.T, e1, e2 error) {
	t.Helper()
	if e1 == nil {
		require.ErrorIs(t, e2, apperr.ErrConflict)
	} else {
		require.NoError(t, e2)
		require.ErrorIs(t, e1, apperr.ErrConflict)
	}
}

func TestAssignRunner_ConcurrentExclusive(t *testing.T) {
	for i := 0; i < 10; i++ {
		db := testutil.NewDB(t).Public
		u1, u2 := testutil.User(t, db), testutil.User(t, db)
		a, b := testutil.Team(t, db, u1), testutil.Team(t, db, u2)
		// Each user also belongs to the other's team, so whichever assignment
		// lands second passes the runner access check and must hit the
		// exclusive conflict (a stranger would get 404 instead).
		testutil.Member(t, db, a, u2, team.RoleMember)
		testutil.Member(t, db, b, u1, team.RoleMember)
		r := testutil.Runner(t, db, u1)
		s := newSvc(db)
		ctx := context.Background()
		e1, e2 := race(
			func() error { return s.AssignRunnerWith(ctx, nil, u1.ID, a.ID, r.ID, false, skipAccess) },
			func() error { return s.AssignRunnerWith(ctx, nil, u2.ID, b.ID, r.ID, false, skipAccess) },
		)
		exactlyOneConflict(t, e1, e2)
		require.EqualValues(t, 1, count(t, db, &team.RunnerAssignment{}, "runner_id = ?", r.ID))
	}
}

func TestAssignRunner_CapUnderConcurrency(t *testing.T) {
	for i := 0; i < 10; i++ {
		db := testutil.NewDB(t).Public
		u := testutil.User(t, db)
		setMaxRunners(t, db, u, 1)
		a := testutil.Team(t, db, u)
		r1, r2 := visibleRunner(t, db, u), visibleRunner(t, db, u)
		s := newSvc(db)
		ctx := context.Background()
		e1, e2 := race(
			func() error { return s.AssignRunner(ctx, nil, u.ID, a.ID, r1.ID, true) },
			func() error { return s.AssignRunner(ctx, nil, u.ID, a.ID, r2.ID, true) },
		)
		exactlyOneConflict(t, e1, e2)
		require.EqualValues(t, 1, count(t, db, &team.RunnerAssignment{}, "team_id = ?", a.ID))
	}
}

func TestAssignRunner_ActorCannotSeeRunner404(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, actor := testutil.User(t, db), testutil.User(t, db)
	a := testutil.Team(t, db, actor)
	other := testutil.Team(t, db, owner)
	r := testutil.Runner(t, db, owner)
	testutil.Assign(t, db, other, r, true)
	s := newSvc(db)
	ctx := context.Background()
	require.ErrorIs(t, s.AssignRunner(ctx, nil, actor.ID, a.ID, r.ID, true), apperr.ErrNotFound)
	// Not an admin of the target team: 404 for a stranger, 403 for a plain member.
	require.ErrorIs(t, s.AssignRunner(ctx, nil, actor.ID, other.ID, r.ID, true), apperr.ErrNotFound)
	testutil.Member(t, db, other, actor, team.RoleMember)
	require.ErrorIs(t, s.AssignRunner(ctx, nil, actor.ID, other.ID, r.ID, true), apperr.ErrForbidden)
	require.ErrorIs(t, s.AssignRunner(ctx, nil, actor.ID, a.ID, 999999, true), apperr.ErrNotFound)
}

func TestAssignRunner_UsesCallerTx(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	a := testutil.Team(t, db, u)
	r := testutil.Runner(t, db, u)
	s := newSvc(db)
	tx := db.Begin()
	require.NoError(t, s.AssignRunnerWith(context.Background(), tx, u.ID, a.ID, r.ID, false, skipAccess))
	require.NoError(t, tx.Rollback().Error)
	require.EqualValues(t, 0, count(t, db, &team.RunnerAssignment{}, "runner_id = ?", r.ID))
}

func TestSetRunnerSharing_ToExclusiveWhileShared409(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	a := testutil.Team(t, db, u)
	r := visibleRunner(t, db, u)
	s := newSvc(db)
	ctx := context.Background()
	require.NoError(t, s.AssignRunner(ctx, nil, u.ID, a.ID, r.ID, true))
	require.ErrorIs(t, s.SetRunnerSharing(ctx, u.ID, a.ID, r.ID, false), apperr.ErrConflict)
	// Alone, it can become exclusive and shared again.
	solo := testutil.Runner(t, db, u)
	testutil.Assign(t, db, a, solo, true)
	require.NoError(t, s.SetRunnerSharing(ctx, u.ID, a.ID, solo.ID, false))
	require.EqualValues(t, 1, count(t, db, &team.RunnerAssignment{}, "runner_id = ? AND is_shared = ?", solo.ID, false))
	require.NoError(t, s.SetRunnerSharing(ctx, u.ID, a.ID, solo.ID, true))
	require.ErrorIs(t, s.SetRunnerSharing(ctx, u.ID, a.ID, 999999, true), apperr.ErrNotFound)
}

func TestUnassign_LastTeamDeletesRunner(t *testing.T) {
	db := testutil.NewDB(t).Public
	u := testutil.User(t, db)
	a := testutil.Team(t, db, u)
	r := testutil.Runner(t, db, u, func(x *runner.Runner) { x.Tags = []string{"docker"} })
	testutil.Assign(t, db, a, r, false)
	testutil.Job(t, db, r)
	deleted, err := newSvc(db).UnassignRunner(context.Background(), u.ID, a.ID, r.ID)
	require.NoError(t, err)
	require.True(t, deleted)
	require.EqualValues(t, 0, count(t, db, &runner.Runner{}, "id = ?", r.ID))
	require.EqualValues(t, 0, count(t, db, &job.Job{}, "runner_id = ?", r.ID))
	require.EqualValues(t, 0, count(t, db, &runner.Tag{}, "runner_id = ?", r.ID))
}

func TestUnassign_OneOfTwoKeepsRunner(t *testing.T) {
	db := testutil.NewDB(t).Public
	u, v := testutil.User(t, db), testutil.User(t, db)
	a, b := testutil.Team(t, db, u), testutil.Team(t, db, v)
	r := testutil.Runner(t, db, u, func(x *runner.Runner) { x.SyncUserID = &u.ID })
	testutil.Assign(t, db, a, r, true)
	testutil.Assign(t, db, b, r, true)
	deleted, err := newSvc(db).UnassignRunner(context.Background(), u.ID, a.ID, r.ID)
	require.NoError(t, err)
	require.False(t, deleted)
	require.EqualValues(t, 1, count(t, db, &runner.Runner{}, "id = ?", r.ID))
	// u is in no remaining team of the runner, so the sync user is cleared.
	require.EqualValues(t, 1, count(t, db, &runner.Runner{}, "id = ? AND sync_user_id IS NULL", r.ID))

	_, err = newSvc(db).UnassignRunner(context.Background(), u.ID, a.ID, r.ID)
	require.ErrorIs(t, err, apperr.ErrNotFound)
}

func TestListTeamRunners(t *testing.T) {
	db := testutil.NewDB(t).Public
	u, other := testutil.User(t, db), testutil.User(t, db)
	a := testutil.Team(t, db, u)
	r := testutil.Runner(t, db, u, func(x *runner.Runner) { x.Tags = []string{"b", "a"} })
	testutil.Assign(t, db, a, r, true)
	s := newSvc(db)
	items, total, err := s.ListTeamRunners(context.Background(), u.ID, a.ID, httpPage(1, 10))
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Equal(t, r.ID, items[0].Runner.ID)
	require.Equal(t, []string{"a", "b"}, items[0].Runner.Tags)
	require.True(t, items[0].IsShared)
	require.False(t, items[0].AssignedAt.IsZero())
	_, _, err = s.ListTeamRunners(context.Background(), other.ID, a.ID, httpPage(1, 10))
	require.ErrorIs(t, err, apperr.ErrNotFound)
}
