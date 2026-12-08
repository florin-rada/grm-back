package runners

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
)

type fakeStore struct {
	rn       runner.Runner
	member   bool
	updated  *runner.Runner
	syncUser *uint64
	inTx     int
}

func (f *fakeStore) Get(context.Context, uint64) (runner.Runner, error) { return f.rn, nil }
func (f *fakeStore) List(_ context.Context, ids []uint64, _ ListFilter, _ httpapi.Page) ([]RunnerView, int64, error) {
	return []RunnerView{{Runner: f.rn}}, 1, nil
}
func (f *fakeStore) UpsertFromGitlab(_ context.Context, _ *gorm.DB, r runner.Runner) (runner.Runner, error) {
	return r, nil
}
func (f *fakeStore) UpdateLocal(_ context.Context, r runner.Runner) error { f.updated = &r; return nil }
func (f *fakeStore) SetSyncUser(_ context.Context, _ uint64, u *uint64) error {
	f.syncUser = u
	return nil
}
func (f *fakeStore) RegisteredIDs(context.Context, string, []int64) (map[int64]uint64, error) {
	return nil, nil
}
func (f *fakeStore) PersonalTeamID(context.Context, uint64) (uint64, error) { return 1, nil }
func (f *fakeStore) UserInRunnerTeams(context.Context, uint64, uint64) (bool, error) {
	return f.member, nil
}
func (f *fakeStore) InTx(_ context.Context, fn func(tx *gorm.DB) error) error {
	f.inTx++
	return fn(nil)
}

type fakePolicy struct{ err error }

func (p fakePolicy) Require(context.Context, uint64, uint64, team.Role) error       { return p.err }
func (p fakePolicy) RequireRunner(context.Context, uint64, uint64, team.Role) error { return p.err }
func (p fakePolicy) VisibleRunnerIDs(context.Context, uint64) ([]uint64, error)     { return nil, nil }

type fakeClients struct {
	url  string
	errs map[uint64]error
}

func (c fakeClients) ForUser(_ context.Context, id uint64) (*gl.Client, string, error) {
	if err := c.errs[id]; err != nil {
		return nil, "", err
	}
	cl, err := gl.NewClient("tok", gl.WithBaseURL(c.url))
	return cl, c.url, err
}

func newSvc(t *testing.T, st *fakeStore, p fakePolicy, fx *gitlabtest.Fake, errs map[uint64]error) *Service {
	t.Helper()
	return NewService(st, p, fakeClients{url: fx.URL(), errs: errs}, nil)
}

func TestUpdate_GitlabFailureLeavesLocalUntouched(t *testing.T) {
	fx := gitlabtest.New(t)
	fx.AddRunner(gl.RunnerDetails{ID: 5, Description: "old"})
	fx.FailNext("/runners/5", http.StatusForbidden)
	st := &fakeStore{rn: runner.Runner{ID: 1, InstanceURL: fx.URL(), GitlabRunnerID: 5}}
	s := newSvc(t, st, fakePolicy{}, fx, nil)

	d := "new"
	_, err := s.Update(context.Background(), 1, 1, UpdateInput{Description: &d})
	require.ErrorIs(t, err, apperr.ErrForbidden)
	require.Nil(t, st.updated)
}

func TestUpdate_PushesThenSavesLocalWithSyncActive(t *testing.T) {
	fx := gitlabtest.New(t)
	fx.AddRunner(gl.RunnerDetails{ID: 5, Description: "old"})
	st := &fakeStore{rn: runner.Runner{ID: 1, InstanceURL: fx.URL(), GitlabRunnerID: 5, SyncActive: true}}
	s := newSvc(t, st, fakePolicy{}, fx, nil)

	d, off, tags := "new", false, []string{"a", "b"}
	_, err := s.Update(context.Background(), 1, 1, UpdateInput{Description: &d, Tags: &tags, SyncActive: &off})
	require.NoError(t, err)
	require.NotNil(t, st.updated)
	require.Equal(t, "new", st.updated.Description)
	require.Equal(t, []string{"a", "b"}, st.updated.Tags)
	require.False(t, st.updated.SyncActive)
	require.Equal(t, uint64(1), st.updated.ID)
}

func TestUpdate_ForbiddenWhenPolicyDenies(t *testing.T) {
	fx := gitlabtest.New(t)
	st := &fakeStore{}
	s := newSvc(t, st, fakePolicy{err: apperr.ErrForbidden}, fx, nil)
	_, err := s.Update(context.Background(), 1, 1, UpdateInput{})
	require.ErrorIs(t, err, apperr.ErrForbidden)
	require.Empty(t, fx.Requests())
}

func TestSetSyncUser_Validation(t *testing.T) {
	fx := gitlabtest.New(t)
	t.Run("not a member", func(t *testing.T) {
		st := &fakeStore{member: false}
		err := newSvc(t, st, fakePolicy{}, fx, nil).SetSyncUser(context.Background(), 1, 1, 2)
		require.ErrorIs(t, err, apperr.ErrValidation)
		require.Nil(t, st.syncUser)
	})
	t.Run("no credentials", func(t *testing.T) {
		st := &fakeStore{member: true}
		s := newSvc(t, st, fakePolicy{}, fx, map[uint64]error{2: apperr.ErrNoGitlabCredentials})
		err := s.SetSyncUser(context.Background(), 1, 1, 2)
		require.ErrorIs(t, err, apperr.ErrValidation)
		require.Nil(t, st.syncUser)
	})
	t.Run("other error passes through", func(t *testing.T) {
		boom := errors.New("boom")
		st := &fakeStore{member: true}
		s := newSvc(t, st, fakePolicy{}, fx, map[uint64]error{2: boom})
		require.ErrorIs(t, s.SetSyncUser(context.Background(), 1, 1, 2), boom)
	})
	t.Run("ok", func(t *testing.T) {
		st := &fakeStore{member: true}
		require.NoError(t, newSvc(t, st, fakePolicy{}, fx, nil).SetSyncUser(context.Background(), 1, 1, 2))
		require.NotNil(t, st.syncUser)
		require.Equal(t, uint64(2), *st.syncUser)
	})
}

func TestRegister_GitlabErrorsMapped(t *testing.T) {
	fx := gitlabtest.New(t)
	st := &fakeStore{}
	s := newSvc(t, st, fakePolicy{}, fx, nil)

	_, err := s.Register(context.Background(), 1, 99, nil, false) // unknown runner
	require.ErrorIs(t, err, apperr.ErrNotFound)

	fx.AddRunner(gl.RunnerDetails{ID: 7})
	fx.FailNext("/runners/7", http.StatusUnauthorized)
	_, err = s.Register(context.Background(), 1, 7, nil, false)
	require.ErrorIs(t, err, apperr.ErrForbidden)
	require.Zero(t, st.inTx, "no transaction before GitLab answered")

	s = newSvc(t, st, fakePolicy{}, fx, map[uint64]error{1: apperr.ErrNoGitlabCredentials})
	_, err = s.Register(context.Background(), 1, 7, nil, false)
	require.ErrorIs(t, err, apperr.ErrNoGitlabCredentials)
}

func TestRegister_RejectsBadID(t *testing.T) {
	fx := gitlabtest.New(t)
	_, err := newSvc(t, &fakeStore{}, fakePolicy{}, fx, nil).Register(context.Background(), 1, 0, nil, false)
	require.ErrorIs(t, err, apperr.ErrValidation)
}

func TestListFromGitlab_Paginates(t *testing.T) {
	fx := gitlabtest.New(t)
	for i := int64(1); i <= 3; i++ {
		fx.AddRunner(gl.RunnerDetails{ID: i})
	}
	out, err := newSvc(t, &fakeStore{}, fakePolicy{}, fx, nil).ListFromGitlab(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, out, 3)
	require.Nil(t, out[0].RegisteredRunnerID)
}

func TestGitlabErr_Mapping(t *testing.T) {
	er := func(code int) error { return &gl.ErrorResponse{StatusCode: code} }
	require.ErrorIs(t, gitlabErr(er(404), nil), apperr.ErrNotFound)
	require.ErrorIs(t, gitlabErr(er(401), nil), apperr.ErrForbidden)
	require.ErrorIs(t, gitlabErr(er(403), nil), apperr.ErrForbidden)
	require.ErrorIs(t, gitlabErr(er(500), nil), apperr.ErrUpstream)
	require.ErrorIs(t, gitlabErr(errors.New("dial"), nil), apperr.ErrUpstream)
}
