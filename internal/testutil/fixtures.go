//go:build integration

package testutil

import (
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/job"
	"github.com/florin-rada/grm-back/internal/models/pipeline"
	"github.com/florin-rada/grm-back/internal/models/project"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
)

// seq makes fixture values unique within the test binary.
var seq atomic.Int64

func next() int64 { return seq.Add(1) }

// nowMs is the current UTC time truncated to the DATETIME(3) precision.
func nowMs() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }

// User inserts a user with a unique email and username.
func User(t *testing.T, db *gorm.DB, mut ...func(*user.User)) user.User {
	t.Helper()
	n := next()
	u := user.User{
		Email:    fmt.Sprintf("user%d@example.com", n),
		Username: fmt.Sprintf("user%d", n),
		FullName: fmt.Sprintf("User %d", n),
	}
	for _, m := range mut {
		m(&u)
	}
	require.NoError(t, db.Create(&u).Error)
	require.NoError(t, db.First(&u, u.ID).Error)
	return u
}

// Team inserts a team owned by owner and the owner's team_members row.
func Team(t *testing.T, db *gorm.DB, owner user.User, mut ...func(*team.Team)) team.Team {
	t.Helper()
	tm := team.Team{Name: fmt.Sprintf("team%d", next()), OwnerID: owner.ID}
	for _, m := range mut {
		m(&tm)
	}
	require.NoError(t, db.Create(&tm).Error)
	require.NoError(t, db.Create(&team.Member{TeamID: tm.ID, UserID: owner.ID, Role: team.RoleOwner}).Error)
	require.NoError(t, db.First(&tm, tm.ID).Error)
	return tm
}

// Member adds u to tm with the given role.
func Member(t *testing.T, db *gorm.DB, tm team.Team, u user.User, role team.Role) {
	t.Helper()
	require.NoError(t, db.Create(&team.Member{TeamID: tm.ID, UserID: u.ID, Role: role}).Error)
}

// Runner inserts a runner with a unique gitlab_runner_id and its r.Tags.
func Runner(t *testing.T, db *gorm.DB, registeredBy user.User, mut ...func(*runner.Runner)) runner.Runner {
	t.Helper()
	r := runner.Runner{
		InstanceURL:    "https://gitlab.example.com",
		GitlabRunnerID: next(),
		Description:    "runner",
		Active:         true,
		Online:         true,
		Status:         "online",
		RunnerType:     "instance_type",
		SyncActive:     true,
		RegisteredBy:   registeredBy.ID,
	}
	for _, m := range mut {
		m(&r)
	}
	tags := r.Tags
	require.NoError(t, db.Create(&r).Error)
	for _, tag := range tags {
		require.NoError(t, db.Create(&runner.Tag{RunnerID: r.ID, Tag: tag}).Error)
	}
	require.NoError(t, db.First(&r, r.ID).Error)
	r.Tags = tags
	return r
}

// Assign assigns r to tm.
func Assign(t *testing.T, db *gorm.DB, tm team.Team, r runner.Runner, shared bool) {
	t.Helper()
	require.NoError(t, db.Create(&team.RunnerAssignment{
		TeamID: tm.ID, RunnerID: r.ID, IsShared: shared, AssignedBy: tm.OwnerID,
	}).Error)
}

// Project inserts a project with a unique gitlab_project_id.
func Project(t *testing.T, db *gorm.DB, mut ...func(*project.Project)) project.Project {
	t.Helper()
	n := next()
	p := project.Project{
		InstanceURL:       "https://gitlab.example.com",
		GitlabProjectID:   n,
		Name:              fmt.Sprintf("project%d", n),
		PathWithNamespace: fmt.Sprintf("group/project%d", n),
		WebURL:            fmt.Sprintf("https://gitlab.example.com/group/project%d", n),
	}
	for _, m := range mut {
		m(&p)
	}
	require.NoError(t, db.Create(&p).Error)
	require.NoError(t, db.First(&p, p.ID).Error)
	return p
}

// Pipeline inserts a pipeline with a unique gitlab_pipeline_id.
func Pipeline(t *testing.T, db *gorm.DB, mut ...func(*pipeline.Pipeline)) pipeline.Pipeline {
	t.Helper()
	n := next()
	now := nowMs()
	p := pipeline.Pipeline{
		InstanceURL:      "https://gitlab.example.com",
		GitlabPipelineID: n,
		IID:              n,
		Ref:              "main",
		Status:           "success",
		CreatedAt:        &now,
		UpdatedAt:        &now,
	}
	for _, m := range mut {
		m(&p)
	}
	require.NoError(t, db.Create(&p).Error)
	require.NoError(t, db.First(&p, p.ID).Error)
	return p
}

// Job inserts a successful 60s job for r, created an hour ago.
func Job(t *testing.T, db *gorm.DB, r runner.Runner, mut ...func(*job.Job)) job.Job {
	t.Helper()
	j := job.Job{
		RunnerID:    r.ID,
		GitlabJobID: next(),
		Name:        "build",
		Stage:       "test",
		Status:      "success",
		Branch:      "main",
		CreatedAt:   nowMs().Add(-time.Hour),
		Duration:    60,
	}
	for _, m := range mut {
		m(&j)
	}
	require.NoError(t, db.Create(&j).Error)
	require.NoError(t, db.First(&j, j.ID).Error)
	return j
}

// CostModel inserts a cost model. The default is a valid global model with rate
// 1 USD created by a fresh user; mut can change it (set Type/TeamID/... for
// other shapes, and CreatedBy to use an existing user).
func CostModel(t *testing.T, db *gorm.DB, mut ...func(*costmodel.CostModel)) costmodel.CostModel {
	t.Helper()
	m := costmodel.CostModel{Type: costmodel.TypeGlobal, Rate: decimal.NewFromInt(1), Currency: "USD"}
	for _, f := range mut {
		f(&m)
	}
	if m.CreatedBy == 0 {
		m.CreatedBy = User(t, db).ID
	}
	require.NoError(t, db.Create(&m).Error)
	require.NoError(t, db.First(&m, m.ID).Error)
	return m
}

// Insight inserts an open idle insight for r with details {"value": 1}; mut can
// change it (e.g. Type, ResolvedAt, Resolution).
func Insight(t *testing.T, db *gorm.DB, r runner.Runner, mut ...func(*insight.Insight)) insight.Insight {
	t.Helper()
	now := nowMs()
	in := insight.Insight{
		RunnerID:    r.ID,
		Type:        insight.TypeIdle,
		Severity:    insight.SeverityWarning,
		Description: "runner is idle",
		Details:     insight.JSONMap{"value": 1},
		DetectedAt:  now,
		LastSeenAt:  now,
	}
	for _, m := range mut {
		m(&in)
	}
	require.NoError(t, db.Create(&in).Error)
	require.NoError(t, db.First(&in, in.ID).Error)
	return in
}
