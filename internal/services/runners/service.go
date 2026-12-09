package runners

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/teams"
)

const (
	descriptionMax = 1000
	tagMax         = 255
	tagsMax        = 100
	glPageSize     = 100
	// glMaxPages bounds ListFromGitlab so a misbehaving server can't loop it.
	glMaxPages = 1000
)

type store interface {
	Get(ctx context.Context, id uint64) (runner.Runner, error)
	List(ctx context.Context, ids []uint64, f ListFilter, p httpapi.Page) ([]RunnerView, int64, error)
	UpsertFromGitlab(ctx context.Context, tx *gorm.DB, r runner.Runner) (runner.Runner, error)
	UpdateLocal(ctx context.Context, r runner.Runner) error
	SetSyncUser(ctx context.Context, runnerID uint64, userID *uint64) error
	RegisteredIDs(ctx context.Context, instanceURL string, gids []int64) (map[int64]uint64, error)
	PersonalTeamID(ctx context.Context, userID uint64) (uint64, error)
	UserInRunnerTeams(ctx context.Context, runnerID, userID uint64) (bool, error)
	MemberTeamIDs(ctx context.Context, userID uint64) ([]uint64, error)
	InTx(ctx context.Context, fn func(tx *gorm.DB) error) error
}

type policy interface {
	Require(ctx context.Context, userID, teamID uint64, min team.Role) error
	RequireRunner(ctx context.Context, userID, runnerID uint64, min team.Role) error
	VisibleRunnerIDs(ctx context.Context, userID uint64) ([]uint64, error)
}

type clients interface {
	ForUser(ctx context.Context, userID uint64) (*gl.Client, string, error)
}

type assigner interface {
	AssignRunnerWith(ctx context.Context, tx *gorm.DB, actorID, teamID, runnerID uint64, shared bool, opts teams.AssignOptions) error
}

// Service implements the runner use cases.
type Service struct {
	repo    store
	access  policy
	factory clients
	teams   assigner
}

// NewService returns a Service.
func NewService(repo store, access policy, factory clients, teams assigner) *Service {
	return &Service{repo: repo, access: access, factory: factory, teams: teams}
}

// UpdateInput is the editable runner state. Nil fields are left unchanged.
// SyncActive is local only; the rest is pushed to GitLab.
type UpdateInput struct {
	Description    *string   `json:"description"`
	Paused         *bool     `json:"paused"`
	Tags           *[]string `json:"tags"`
	RunUntagged    *bool     `json:"run_untagged"`
	MaximumTimeout *int64    `json:"maximum_timeout"`
	Locked         *bool     `json:"locked"`
	SyncActive     *bool     `json:"sync_active"`
}

// GitlabRunnerView is a runner the caller's GitLab credential can list.
type GitlabRunnerView struct {
	ID                 int64   `json:"id"`
	Description        string  `json:"description"`
	Paused             bool    `json:"paused"`
	Active             bool    `json:"active"`
	IsShared           bool    `json:"is_shared"`
	RunnerType         string  `json:"runner_type"`
	Name               string  `json:"name"`
	Online             bool    `json:"online"`
	Status             string  `json:"status"`
	RegisteredRunnerID *uint64 `json:"registered_runner_id"`
}

// gitlabErr maps a GitLab client error to an application error.
func gitlabErr(err error, resp *gl.Response) error {
	if errors.Is(err, gl.ErrNotFound) || (resp != nil && resp.StatusCode == http.StatusNotFound) {
		return apperr.Wrap(apperr.ErrNotFound, "runner not found on GitLab", err)
	}
	if gitlabx.IsAuthError(err) {
		return apperr.Wrap(apperr.ErrForbidden, "GitLab denied access to runner", err)
	}
	return apperr.Wrap(apperr.ErrUpstream, "gitlab error", err)
}

// errUpdateScope explains a 403 on a runner update. GitLab sign-in only
// grants read_api, and editing a runner needs a token with the api scope.
var errUpdateScope = apperr.Validation("GitLab refused the runner update: it needs a GitLab token with the " +
	"api scope (GitLab sign-in grants read-only access; add a personal access token with the api scope) " +
	"and permission to manage this runner on GitLab")

// updateErr is gitlabErr for writes: a 403 is a scope or permission problem
// the user can fix, so it is a 422 with guidance rather than a bare 403.
func updateErr(err error, resp *gl.Response) error {
	var er *gl.ErrorResponse
	if (resp != nil && resp.StatusCode == http.StatusForbidden) ||
		(errors.As(err, &er) && er.Response != nil && er.Response.StatusCode == http.StatusForbidden) {
		return errUpdateScope
	}
	return gitlabErr(err, resp)
}

func (s *Service) view(ctx context.Context, actorID, id uint64) (RunnerView, error) {
	vs, _, err := s.repo.List(ctx, []uint64{id}, ListFilter{}, httpapi.Page{Page: 1, PerPage: 1})
	if err != nil {
		return RunnerView{}, err
	}
	if len(vs) == 0 {
		return RunnerView{}, notFound("runner not found")
	}
	if err := s.onlyOwnTeams(ctx, actorID, vs); err != nil {
		return RunnerView{}, err
	}
	return vs[0], nil
}

// onlyOwnTeams drops from each view the teams the actor is not a member of,
// so a shared runner never reveals other tenants' team names or ids.
func (s *Service) onlyOwnTeams(ctx context.Context, actorID uint64, vs []RunnerView) error {
	ids, err := s.repo.MemberTeamIDs(ctx, actorID)
	if err != nil {
		return err
	}
	mine := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		mine[id] = true
	}
	for i := range vs {
		kept := make([]TeamRef, 0, len(vs[i].Teams))
		for _, t := range vs[i].Teams {
			if mine[t.ID] {
				kept = append(kept, t)
			}
		}
		vs[i].Teams = kept
	}
	return nil
}

// Register adds the GitLab runner to a team (the actor's personal team when
// teamID is nil). The actor must be an admin of the team and be able to read
// the runner with their GitLab credentials.
func (s *Service) Register(ctx context.Context, actorID uint64, gitlabRunnerID int64, teamID *uint64, shared bool) (RunnerView, error) {
	if gitlabRunnerID <= 0 {
		return RunnerView{}, apperr.Validation("gitlab_runner_id must be a positive integer")
	}
	var tid uint64
	if teamID != nil {
		tid = *teamID
	} else {
		var err error
		if tid, err = s.repo.PersonalTeamID(ctx, actorID); err != nil {
			return RunnerView{}, err
		}
	}
	if err := s.access.Require(ctx, actorID, tid, team.RoleAdmin); err != nil {
		return RunnerView{}, err
	}
	cl, instanceURL, err := s.factory.ForUser(ctx, actorID)
	if err != nil {
		return RunnerView{}, err
	}
	// All GitLab calls happen before the transaction (it may be re-run).
	rd, resp, err := cl.Runners.GetRunnerDetails(gitlabRunnerID, gl.WithContext(ctx))
	if err != nil {
		return RunnerView{}, gitlabErr(err, resp)
	}
	rn := gitlabx.RunnerFromDetails(instanceURL, rd)
	rn.GitlabRunnerID = gitlabRunnerID
	rn.SyncActive = true
	rn.RegisteredBy = actorID
	rn.SyncUserID = &actorID

	var saved runner.Runner
	// Retried on deadlock, so it must stay free of outside side effects.
	err = s.repo.InTx(ctx, func(tx *gorm.DB) error {
		var err error
		if saved, err = s.repo.UpsertFromGitlab(ctx, tx, rn); err != nil {
			return err
		}
		return s.teams.AssignRunnerWith(ctx, tx, actorID, tid, saved.ID, shared, teams.AssignOptions{SkipRunnerAccessCheck: true})
	})
	if err != nil {
		return RunnerView{}, err
	}
	return s.view(ctx, actorID, saved.ID)
}

// List returns the runners visible to the actor.
func (s *Service) List(ctx context.Context, actorID uint64, f ListFilter, p httpapi.Page) ([]RunnerView, int64, error) {
	if f.TeamID != 0 {
		if err := s.access.Require(ctx, actorID, f.TeamID, team.RoleMember); err != nil {
			return nil, 0, err
		}
	}
	ids, err := s.access.VisibleRunnerIDs(ctx, actorID)
	if err != nil {
		return nil, 0, err
	}
	vs, total, err := s.repo.List(ctx, ids, f, p)
	if err != nil {
		return nil, 0, err
	}
	if err := s.onlyOwnTeams(ctx, actorID, vs); err != nil {
		return nil, 0, err
	}
	return vs, total, nil
}

// Get returns a runner to a member of one of its teams.
func (s *Service) Get(ctx context.Context, actorID, runnerID uint64) (RunnerView, error) {
	if err := s.access.RequireRunner(ctx, actorID, runnerID, team.RoleMember); err != nil {
		return RunnerView{}, err
	}
	return s.view(ctx, actorID, runnerID)
}

func validateUpdate(in UpdateInput) error {
	if in.Description != nil && utf8.RuneCountInString(*in.Description) > descriptionMax {
		return apperr.Validation("description must be at most 1000 characters")
	}
	if in.MaximumTimeout != nil && *in.MaximumTimeout < 0 {
		return apperr.Validation("maximum_timeout must not be negative")
	}
	if in.Tags != nil {
		if len(*in.Tags) > tagsMax {
			return apperr.Validation("at most 100 tags")
		}
		for _, t := range *in.Tags {
			if n := utf8.RuneCountInString(strings.TrimSpace(t)); n < 1 || n > tagMax {
				return apperr.Validation("a tag must be 1 to 255 characters")
			}
		}
	}
	return nil
}

// Update pushes the change to GitLab with the actor's credentials and then
// saves it locally. If GitLab refuses, nothing changes locally.
func (s *Service) Update(ctx context.Context, actorID, runnerID uint64, in UpdateInput) (RunnerView, error) {
	if err := s.access.RequireRunner(ctx, actorID, runnerID, team.RoleAdmin); err != nil {
		return RunnerView{}, err
	}
	if err := validateUpdate(in); err != nil {
		return RunnerView{}, err
	}
	rn, err := s.repo.Get(ctx, runnerID)
	if err != nil {
		return RunnerView{}, err
	}
	if !in.touchesGitlab() { // sync_active only: a local setting, no GitLab call
		if in.SyncActive != nil {
			rn.SyncActive = *in.SyncActive
			if err := s.repo.UpdateLocal(ctx, rn); err != nil {
				return RunnerView{}, err
			}
		}
		return s.view(ctx, actorID, runnerID)
	}
	cl, instanceURL, err := s.factory.ForUser(ctx, actorID)
	if err != nil {
		return RunnerView{}, err
	}
	if instanceURL != rn.InstanceURL {
		return RunnerView{}, apperr.Validation("your GitLab credentials are for a different instance than this runner")
	}
	opts := &gl.UpdateRunnerDetailsOptions{
		Description: in.Description, Paused: in.Paused, RunUntagged: in.RunUntagged,
		Locked: in.Locked, MaximumTimeout: in.MaximumTimeout,
	}
	if in.Tags != nil {
		tags := make([]string, len(*in.Tags))
		for i, t := range *in.Tags {
			tags[i] = strings.TrimSpace(t)
		}
		opts.TagList = &tags
	}
	rd, resp, err := cl.Runners.UpdateRunnerDetails(rn.GitlabRunnerID, opts, gl.WithContext(ctx))
	if err != nil {
		return RunnerView{}, updateErr(err, resp)
	}
	updated := gitlabx.RunnerFromDetails(rn.InstanceURL, rd)
	updated.ID = rn.ID
	updated.SyncActive = rn.SyncActive
	if in.SyncActive != nil {
		updated.SyncActive = *in.SyncActive
	}
	if err := s.repo.UpdateLocal(ctx, updated); err != nil {
		return RunnerView{}, err
	}
	return s.view(ctx, actorID, runnerID)
}

// SetSyncUser makes userID the user whose credentials synchronize the runner.
// The actor must be an admin; the target must be a member of one of the
// runner's teams and have GitLab credentials.
func (s *Service) SetSyncUser(ctx context.Context, actorID, runnerID, userID uint64) error {
	if err := s.access.RequireRunner(ctx, actorID, runnerID, team.RoleAdmin); err != nil {
		return err
	}
	ok, err := s.repo.UserInRunnerTeams(ctx, runnerID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Validation("user is not a member of any of the runner's teams")
	}
	_, instanceURL, err := s.factory.ForUser(ctx, userID)
	if err != nil {
		if errors.Is(err, apperr.ErrNoGitlabCredentials) {
			return apperr.Validation("user has no GitLab credentials")
		}
		return err
	}
	rn, err := s.repo.Get(ctx, runnerID)
	if err != nil {
		return err
	}
	if instanceURL != rn.InstanceURL {
		return apperr.Validation("user's GitLab credentials are for a different instance than this runner")
	}
	return s.repo.SetSyncUser(ctx, runnerID, &userID)
}

// ListFromGitlab lists the runners the actor's GitLab credential can see,
// marking those already registered.
func (s *Service) ListFromGitlab(ctx context.Context, actorID uint64) ([]GitlabRunnerView, error) {
	cl, instanceURL, err := s.factory.ForUser(ctx, actorID)
	if err != nil {
		return nil, err
	}
	out := []GitlabRunnerView{}
	var gids []int64
	opt := &gl.ListRunnersOptions{ListOptions: gl.ListOptions{Page: 1, PerPage: glPageSize}}
	for i := 0; i < glMaxPages; i++ {
		rs, resp, err := cl.Runners.ListRunners(opt, gl.WithContext(ctx))
		if err != nil {
			return nil, gitlabErr(err, resp)
		}
		for _, r := range rs {
			out = append(out, GitlabRunnerView{
				ID: r.ID, Description: r.Description, Paused: r.Paused, Active: r.Active, IsShared: r.IsShared,
				RunnerType: r.RunnerType, Name: r.Name, Online: r.Online, Status: r.Status,
			})
			gids = append(gids, r.ID)
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	reg, err := s.repo.RegisteredIDs(ctx, instanceURL, gids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if id, ok := reg[out[i].ID]; ok {
			id := id
			out[i].RegisteredRunnerID = &id
		}
	}
	return out, nil
}

// touchesGitlab reports whether the update changes any GitLab-owned field.
func (in UpdateInput) touchesGitlab() bool {
	return in.Description != nil || in.Paused != nil || in.Tags != nil || in.RunUntagged != nil ||
		in.MaximumTimeout != nil || in.Locked != nil
}
