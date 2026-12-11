package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/email"
	"github.com/florin-rada/grm-back/internal/models/alert"
	"github.com/florin-rada/grm-back/internal/models/insight"
	"github.com/florin-rada/grm-back/internal/services/access"
)

// EvalResult counts what one evaluation did.
type EvalResult struct {
	UsersNotified int
	Deliveries    int
	SendFailures  int
}

// Evaluator turns open insights into one emailed digest per user.
type Evaluator struct {
	db      *gorm.DB
	access  *access.Service
	mailer  email.Mailer
	baseURL string
	now     func() time.Time
	log     *slog.Logger
}

// NewEvaluator builds an Evaluator over the public database.
func NewEvaluator(db *gorm.DB, acc *access.Service, mailer email.Mailer, baseURL string,
	now func() time.Time, log *slog.Logger) *Evaluator {
	return &Evaluator{db: db, access: acc, mailer: mailer, baseURL: baseURL, now: now, log: log}
}

// Run evaluates and logs the counts; it is the scheduler task.
func (e *Evaluator) Run(ctx context.Context) error {
	res, err := e.Evaluate(ctx)
	e.log.Info("alerts run finished",
		"users_notified", res.UsersNotified,
		"deliveries", res.Deliveries,
		"send_failures", res.SendFailures,
	)
	return err
}

// pair is one (rule, insight) match.
type pair struct {
	ruleID uint64
	in     insight.Insight
}

// thresholdPasses reports whether in satisfies the rule's threshold. A rule
// without a threshold, or one whose threshold does not apply to the insight's
// type, always passes; otherwise details.value must be a number >= threshold.
func thresholdPasses(r alert.Rule, in insight.Insight) bool {
	if r.Threshold == nil || !alert.ThresholdApplies(r.Type, in.Type) {
		return true
	}
	v, ok := in.Details["value"].(float64)
	if !ok {
		return false
	}
	return decimal.NewFromFloat(v).GreaterThanOrEqual(*r.Threshold)
}

// digestGroup is everything to email one user.
type digestGroup struct {
	insights []insight.Insight // deduplicated, ordered detected_at DESC, id DESC
	pairs    []pair
}

// groupByUser deduplicates insights within each user and orders them.
func groupByUser(byUser map[uint64][]pair) map[uint64]*digestGroup {
	out := make(map[uint64]*digestGroup, len(byUser))
	for uid, pairs := range byUser {
		g := &digestGroup{pairs: pairs}
		seen := map[uint64]bool{}
		for _, p := range pairs {
			if !seen[p.in.ID] {
				seen[p.in.ID] = true
				g.insights = append(g.insights, p.in)
			}
		}
		sort.SliceStable(g.insights, func(i, j int) bool {
			a, b := g.insights[i], g.insights[j]
			if !a.DetectedAt.Equal(b.DetectedAt) {
				return a.DetectedAt.After(b.DetectedAt)
			}
			return a.ID > b.ID
		})
		out[uid] = g
	}
	return out
}

// Evaluate matches open insights against enabled rules and emails one digest
// per user. Send failures are counted, not returned; database errors are.
func (e *Evaluator) Evaluate(ctx context.Context) (EvalResult, error) {
	var res EvalResult
	var rules []alert.Rule
	if err := e.db.WithContext(ctx).Where("enabled = ?", true).Order("id").Find(&rules).Error; err != nil {
		return res, fmt.Errorf("alerts: load rules: %w", err)
	}
	byUser := map[uint64][]pair{}
	for _, r := range rules {
		pairs, err := e.matchRule(ctx, r)
		if err != nil {
			return res, err
		}
		if len(pairs) > 0 {
			byUser[r.UserID] = append(byUser[r.UserID], pairs...)
		}
	}
	groups := groupByUser(byUser)
	userIDs := make([]uint64, 0, len(groups))
	for uid := range groups {
		userIDs = append(userIDs, uid)
	}
	slices.Sort(userIDs)

	for _, uid := range userIDs {
		out, n, err := e.notify(ctx, uid, groups[uid])
		if err != nil {
			return res, err
		}
		switch out {
		case notifySent:
			res.UsersNotified++
			res.Deliveries += n
		case notifySendFailed:
			res.SendFailures++
		}
	}
	return res, nil
}

// matchRule returns the undelivered open insights that match r.
func (e *Evaluator) matchRule(ctx context.Context, r alert.Rule) ([]pair, error) {
	types := alert.InsightTypes(r.Type)
	if len(types) == 0 {
		return nil, nil
	}
	scope, err := e.access.VisibleRunnerIDs(ctx, r.UserID)
	if err != nil {
		return nil, fmt.Errorf("alerts: visible runners: %w", err)
	}
	if r.TeamID != nil {
		var members int64
		if err := e.db.WithContext(ctx).Table("team_members").
			Where("team_id = ? AND user_id = ?", *r.TeamID, r.UserID).Count(&members).Error; err != nil {
			return nil, fmt.Errorf("alerts: team membership: %w", err)
		}
		if members == 0 || len(scope) == 0 {
			return nil, nil
		}
		var teamRunners []uint64
		if err := e.db.WithContext(ctx).Table("team_runners").
			Where("team_id = ? AND runner_id IN ?", *r.TeamID, scope).
			Pluck("runner_id", &teamRunners).Error; err != nil {
			return nil, fmt.Errorf("alerts: team runners: %w", err)
		}
		scope = teamRunners
	}
	if len(scope) == 0 {
		return nil, nil
	}
	typeStrs := make([]string, len(types))
	for i, t := range types {
		typeStrs[i] = string(t)
	}
	var found []insight.Insight
	err = e.db.WithContext(ctx).
		Where("resolved_at IS NULL AND runner_id IN ? AND type IN ?", scope, typeStrs).
		Where("NOT EXISTS (SELECT 1 FROM alert_deliveries d WHERE d.alert_rule_id = ? AND d.insight_id = insights.id)", r.ID).
		Order("detected_at DESC, id DESC").Find(&found).Error
	if err != nil {
		return nil, fmt.Errorf("alerts: load insights: %w", err)
	}
	var out []pair
	for _, in := range found {
		if thresholdPasses(r, in) {
			out = append(out, pair{ruleID: r.ID, in: in})
		}
	}
	return out, nil
}

// notifyOutcome says what notify did for one user.
type notifyOutcome int

const (
	notifySkipped    notifyOutcome = iota // nothing sent (no email address)
	notifySent                            // sent and deliveries recorded
	notifySendFailed                      // the mailer failed; nothing recorded
)

// notify emails one user's digest and records the deliveries. On notifySent,
// n is the number of delivery pairs recorded.
func (e *Evaluator) notify(ctx context.Context, uid uint64, g *digestGroup) (out notifyOutcome, n int, err error) {
	var to string
	var emails []string
	if err := e.db.WithContext(ctx).Table("users").Where("id = ?", uid).Pluck("email", &emails).Error; err != nil {
		return notifySkipped, 0, fmt.Errorf("alerts: load user: %w", err)
	}
	if len(emails) > 0 {
		to = emails[0]
	}
	if to == "" {
		e.log.Warn("alerts: user has no email address, skipping", "user_id", uid)
		return notifySkipped, 0, nil
	}

	runnerIDs := make([]uint64, 0, len(g.insights))
	for _, in := range g.insights {
		if !slices.Contains(runnerIDs, in.RunnerID) {
			runnerIDs = append(runnerIDs, in.RunnerID)
		}
	}
	var runners []struct {
		ID          uint64
		Description string
	}
	if err := e.db.WithContext(ctx).Table("runners").Select("id, description").
		Where("id IN ?", runnerIDs).Find(&runners).Error; err != nil {
		return notifySkipped, 0, fmt.Errorf("alerts: load runners: %w", err)
	}
	desc := make(map[uint64]string, len(runners))
	for _, r := range runners {
		desc[r.ID] = r.Description
	}
	items := make([]email.DigestItem, len(g.insights))
	for i, in := range g.insights {
		items[i] = email.DigestItem{
			RunnerID:          in.RunnerID,
			RunnerDescription: desc[in.RunnerID],
			InsightType:       string(in.Type),
			Severity:          string(in.Severity),
			Description:       in.Description,
			DetectedAt:        in.DetectedAt,
		}
	}
	msg, err := email.RenderDigest(e.baseURL, items)
	if err != nil {
		return notifySkipped, 0, fmt.Errorf("alerts: render digest: %w", err)
	}
	msg.To = []string{to}
	if err := e.mailer.Send(ctx, msg); err != nil {
		// SMTP errors can quote the recipient; keep the address out of logs.
		e.log.Error("alerts: send digest failed", "user_id", uid, "insights", len(items),
			"error", strings.ReplaceAll(err.Error(), to, "<recipient>"))
		return notifySendFailed, 0, nil
	}

	// If this insert fails after a successful send, the next run emails the
	// same digest again; a duplicate email is accepted over a lost alert.
	sentAt := e.now().UTC()
	rows := make([]alert.Delivery, len(g.pairs))
	for i, p := range g.pairs {
		rows[i] = alert.Delivery{AlertRuleID: p.ruleID, InsightID: p.in.ID, SentAt: sentAt}
	}
	if err := database.WithTxRetry(ctx, e.db, func(tx *gorm.DB) error {
		// ON CONFLICT DO NOTHING skips duplicate (rule, insight) pairs and keeps
		// the transaction usable. It does not swallow a foreign key violation
		// (an insight deleted meanwhile): the error is returned and the next
		// run re-sends.
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
	}); err != nil {
		return notifySkipped, 0, fmt.Errorf("alerts: record deliveries: %w", err)
	}
	return notifySent, len(rows), nil
}
