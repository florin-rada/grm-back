//go:build integration

package alerts_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/email/emailtest"
	"github.com/florin-rada/grm-back/internal/models/alert"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	svc "github.com/florin-rada/grm-back/internal/services/alerts"
	"github.com/florin-rada/grm-back/internal/testutil"
)

type evalEnv struct {
	db     *gorm.DB
	mailer *emailtest.RecordingMailer
	ev     *svc.Evaluator
	owner  user.User
	team   team.Team
	r      runner.Runner
}

func newEvalEnv(t *testing.T) *evalEnv {
	t.Helper()
	db := testutil.NewDB(t).Public
	m := &emailtest.RecordingMailer{}
	ev := svc.NewEvaluator(db, access.NewService(access.NewRepository(db)), m,
		"https://grm.example.com", time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)))
	owner := testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	r := testutil.Runner(t, db, owner)
	testutil.Assign(t, db, tm, r, false)
	return &evalEnv{db: db, mailer: m, ev: ev, owner: owner, team: tm, r: r}
}

func (e *evalEnv) rule(t *testing.T, mut ...func(*alert.Rule)) alert.Rule {
	t.Helper()
	r := alert.Rule{UserID: e.owner.ID, Type: alert.RuleRunnerInactivity, Channel: alert.ChannelEmail, Enabled: true}
	for _, m := range mut {
		m(&r)
	}
	require.NoError(t, e.db.Create(&r).Error)
	return r
}

func (e *evalEnv) deliveries(t *testing.T) int64 {
	t.Helper()
	var n int64
	require.NoError(t, e.db.Model(&alert.Delivery{}).Count(&n).Error)
	return n
}

func TestEvaluate_SendsDigestOnce(t *testing.T) {
	e := newEvalEnv(t)
	e.rule(t)
	testutil.Insight(t, e.db, e.r)

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{UsersNotified: 1, Deliveries: 1}, res)
	require.Len(t, e.mailer.Sent, 1)
	require.Equal(t, []string{e.owner.Email}, e.mailer.Sent[0].To)

	res, err = e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{}, res)
	require.Len(t, e.mailer.Sent, 1)
}

func TestEvaluate_TwoRulesOneDigest(t *testing.T) {
	e := newEvalEnv(t)
	e.rule(t)
	e.rule(t, func(r *alert.Rule) { r.TeamID = &e.team.ID })
	testutil.Insight(t, e.db, e.r, func(in *insight.Insight) { in.Description = "matched-by-two-rules" })

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, res.UsersNotified)
	require.Equal(t, 2, res.Deliveries)
	require.Len(t, e.mailer.Sent, 1)
	require.Equal(t, 1, strings.Count(e.mailer.Sent[0].TextBody, "matched-by-two-rules"))
	require.EqualValues(t, 2, e.deliveries(t))
}

func TestEvaluate_TeamRuleScopedToTeamRunners(t *testing.T) {
	e := newEvalEnv(t)
	// A second runner the owner sees through another team only.
	team2 := testutil.Team(t, e.db, e.owner)
	r2 := testutil.Runner(t, e.db, e.owner)
	testutil.Assign(t, e.db, team2, r2, false)
	e.rule(t, func(r *alert.Rule) { r.TeamID = &e.team.ID })
	in := testutil.Insight(t, e.db, e.r, func(in *insight.Insight) { in.Description = "in-team-runner" })
	testutil.Insight(t, e.db, r2, func(in *insight.Insight) { in.Description = "other-team-runner" })

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{UsersNotified: 1, Deliveries: 1}, res)
	require.Len(t, e.mailer.Sent, 1)
	require.Contains(t, e.mailer.Sent[0].TextBody, "in-team-runner")
	require.NotContains(t, e.mailer.Sent[0].TextBody, "other-team-runner")
	var d alert.Delivery
	require.NoError(t, e.db.First(&d).Error)
	require.Equal(t, in.ID, d.InsightID)
}

func TestEvaluate_ThresholdFilters(t *testing.T) {
	e := newEvalEnv(t)
	th := decimal.NewFromInt(40)
	e.rule(t, func(r *alert.Rule) { r.Type = alert.RuleHighFailureRate; r.Threshold = &th })
	testutil.Insight(t, e.db, e.r, func(in *insight.Insight) {
		in.Type = insight.TypeHighFailureRate
		in.Details = insight.JSONMap{"value": 30}
	})

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{}, res)
	require.Empty(t, e.mailer.Sent)
}

func TestEvaluate_RuleTeamNoLongerMember_Skipped(t *testing.T) {
	e := newEvalEnv(t)
	other := testutil.User(t, e.db)
	testutil.Member(t, e.db, e.team, other, team.RoleMember)
	// other still sees e.r through a second team, so only the membership
	// check (not an empty scope) can stop the rule for e.team.
	team2 := testutil.Team(t, e.db, e.owner)
	testutil.Member(t, e.db, team2, other, team.RoleMember)
	testutil.Assign(t, e.db, team2, e.r, false)
	e.rule(t, func(r *alert.Rule) { r.UserID = other.ID; r.TeamID = &e.team.ID })
	testutil.Insight(t, e.db, e.r)
	require.NoError(t, e.db.Exec("DELETE FROM team_members WHERE team_id = ? AND user_id = ?", e.team.ID, other.ID).Error)

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{}, res)
	require.Empty(t, e.mailer.Sent)
}

func TestEvaluate_SendFailure_NoDeliveryRows_RetriedNextRun(t *testing.T) {
	e := newEvalEnv(t)
	e.rule(t)
	testutil.Insight(t, e.db, e.r)

	e.mailer.Err = errors.New("smtp down")
	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{SendFailures: 1}, res)
	require.EqualValues(t, 0, e.deliveries(t))

	e.mailer.Err = nil
	res, err = e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{UsersNotified: 1, Deliveries: 1}, res)
	require.Len(t, e.mailer.Sent, 1)
}

func TestEvaluate_DisabledRule(t *testing.T) {
	e := newEvalEnv(t)
	e.rule(t)
	require.NoError(t, e.db.Model(&alert.Rule{}).Where("user_id = ?", e.owner.ID).Update("enabled", false).Error)
	testutil.Insight(t, e.db, e.r)

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{}, res)
	require.Empty(t, e.mailer.Sent)
}

func TestEvaluate_ReopenedInsightAlertsAgain(t *testing.T) {
	e := newEvalEnv(t)
	e.rule(t)
	first := testutil.Insight(t, e.db, e.r)

	_, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Len(t, e.mailer.Sent, 1)

	// The insight is resolved and later detected again as a new row.
	now := time.Now().UTC()
	require.NoError(t, e.db.Model(&insight.Insight{}).Where("id = ?", first.ID).Update("resolved_at", now).Error)
	testutil.Insight(t, e.db, e.r)

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{UsersNotified: 1, Deliveries: 1}, res)
	require.Len(t, e.mailer.Sent, 2)
}

func TestEvaluate_UserWithoutEmail_SkippedOthersNotified(t *testing.T) {
	e := newEvalEnv(t)
	noMail := testutil.User(t, e.db)
	testutil.Member(t, e.db, e.team, noMail, team.RoleMember)
	require.NoError(t, e.db.Model(&user.User{}).Where("id = ?", noMail.ID).Update("email", "").Error)
	e.rule(t)
	e.rule(t, func(r *alert.Rule) { r.UserID = noMail.ID })
	testutil.Insight(t, e.db, e.r)

	res, err := e.ev.Evaluate(context.Background())
	require.NoError(t, err)
	require.Equal(t, svc.EvalResult{UsersNotified: 1, Deliveries: 1}, res)
	require.Len(t, e.mailer.Sent, 1)
	require.Equal(t, []string{e.owner.Email}, e.mailer.Sent[0].To)
}
