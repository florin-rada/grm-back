# Phase 09: Alerts & Email — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Read `docs/plans/00-index.md` first.

**Goal:** Users define alert rules. After each insights run, open insights that match a rule are emailed to the rule's owner, in one digest per user, and each (rule, insight) pair is emailed at most once.

**Architecture:** ADR-0011 (rule types, mapping, delivery idempotency), ADR-0012 (Mailer, SMTP). The evaluator runs as the scheduler task `alerts` with `After: "insights"`.

**Tech Stack:** `github.com/wneessen/go-mail`, `text/template`, `html/template`, `embed`.

**Spec:** `../todo.md` § Alerts & Notifications, ADR-0011, ADR-0012.

## Global Constraints
- Migration `public/000004_alerts` (reserved). `ExpectedPublicVersion = 4`.
- Config `SMTP SMTP `envPrefix:"SMTP_"``: `Host` (empty = use `LogMailer`), `Port` (587), `Username`, `Password` (secret), `From` (required when Host is set), `TLS` (`starttls|tls|none`, default starttls), `Timeout` (10s). Also `App.BaseURL` (`APP_BASE_URL`, default `http://localhost:5173`), used for links in emails.
- A rule fires for **every currently open** insight that matches and hasn't been delivered for that rule, including insights that were already open when the rule was created. This is intended: a new rule reports existing problems once.
- Rule type → insight types, and what `threshold` applies to (`details.value >= threshold`; a NULL threshold always matches):

| rule type | insight types | threshold applies to |
|---|---|---|
| `cost_spike` | cost_spike | cost_spike (increase %) |
| `high_failure_rate` | high_failure_rate | high_failure_rate (failure %) |
| `runner_inactivity` | idle, underutilized | idle only (hours); underutilized always matches |
| `runner_health` | zombie, sync_failure | zombie only (hours); sync_failure always matches |

- Routes (authed): `POST /alert_rules` `{type, team_id?, threshold?, enabled? (default true)}` → 201; `GET /alert_rules` (own only, paginated); `PUT /alert_rules/:id` `{team_id?, threshold?, enabled}`; `DELETE /alert_rules/:id` → 204. Another user's rule → 404. `team_id` requires the caller to be a member (member role is enough, since rules are personal notifications).

## Review Focus
1. **An SMTP send fails**: no `alert_deliveries` rows are written, and the next run retries. Test: `TestEvaluate_SendFailure_NoDeliveryRows_RetriedNextRun`.
2. **The user has left the rule's team**: the rule matches nothing (it never leaks insights from runners the user can no longer see). Test: `TestEvaluate_RuleTeamNoLongerMember_Skipped`.
3. **Two rules of the same user match the same insight**: one email (digest), two delivery rows. Test: `TestEvaluate_TwoRulesOneDigest`.
4. **Header injection through an insight description or runner description** (a newline in the subject): the subject is fixed text, and user data appears only in escaped bodies. Test: `TestDigest_SubjectConstant_HTMLEscaped`.
5. **A disabled rule** never fires, and re-enabling it doesn't resend pairs that were already delivered. Test: `TestEvaluate_DisabledRule`.

---

### Task 1: Email package

**Files:**
- Create: `internal/email/email.go`, `smtp.go`, `log.go`, `templates/digest.txt.tmpl`, `templates/digest.html.tmpl`, `render.go`, `render_test.go`, `smtp_test.go`; `internal/email/emailtest/recording.go`
- Modify: `internal/config/config.go` (`SMTP`, `App`)

**Interfaces:**
```go
type Message struct{ To []string; Subject, TextBody, HTMLBody string }
type Mailer interface{ Send(ctx context.Context, m Message) error }
func NewSMTPMailer(cfg config.SMTP) (*SMTPMailer, error)
func NewLogMailer(l *slog.Logger) *LogMailer
func FromConfig(cfg config.SMTP, l *slog.Logger) (Mailer, error)     // Host == "" → LogMailer
type DigestItem struct{ RunnerID uint64; RunnerDescription, InsightType, Severity, Description string; DetectedAt time.Time; URL string }
func RenderDigest(baseURL string, items []DigestItem) (Message, error)   // Subject: "GRM alerts: N new issue(s)"; To set by the caller
// emailtest
type RecordingMailer struct{ Sent []email.Message; Err error }        // Err != nil → Send returns it and records nothing
```
- [ ] **Step 1: Failing tests:** `TestRenderDigest` (2 items → the subject says "2 new issue(s)", both descriptions appear in the text body, the URL is `baseURL + "/runners/<id>"`), `TestDigest_SubjectConstant_HTMLEscaped` (a description `"<script>\nBcc: x"` → the HTML body contains `&lt;script&gt;`, the subject is unchanged), `TestSMTPMailer_SendsToFakeServer`. For the last one, use a minimal in-test SMTP listener (accept EHLO, MAIL, RCPT, DATA, QUIT on `127.0.0.1:0` with `TLS=none`) and assert that the received DATA contains the subject. `TestFromConfig_EmptyHostIsLogMailer`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(email): Mailer interface, SMTP and log implementations, digest template`. Tick "Implement email sending logic" and "Delete or implement src/models/email" in `../todo.md`.

### Task 2: Alert rules schema and CRUD

**Files:**
- Create: `migrations/public/000004_alerts.up.sql` / `.down.sql`, `internal/models/alert/alert.go`, `internal/services/alerts/rules_repository.go`, `rules_service.go`, `rules_integration_test.go`, `internal/controllers/alerts/alerts.go`
- Modify: `internal/database/version.go`

**Migration (exact):**
```sql
CREATE TABLE alert_rules (
  id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
  user_id BIGINT UNSIGNED NOT NULL, team_id BIGINT UNSIGNED NULL,
  type ENUM('cost_spike','runner_health','runner_inactivity','high_failure_rate') NOT NULL,
  threshold DECIMAL(18,6) NULL, channel ENUM('email') NOT NULL DEFAULT 'email', enabled BOOLEAN NOT NULL DEFAULT TRUE,
  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  KEY ix_alert_rules_user (user_id),
  CONSTRAINT fk_ar_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_ar_team FOREIGN KEY (team_id) REFERENCES teams(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
CREATE TABLE alert_deliveries (
  alert_rule_id BIGINT UNSIGNED NOT NULL, insight_id BIGINT UNSIGNED NOT NULL,
  sent_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (alert_rule_id, insight_id),
  CONSTRAINT fk_ad_rule FOREIGN KEY (alert_rule_id) REFERENCES alert_rules(id) ON DELETE CASCADE,
  CONSTRAINT fk_ad_insight FOREIGN KEY (insight_id) REFERENCES insights(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
```
**Interfaces:**
```go
// models/alert
type RuleType string // RuleCostSpike, RuleRunnerHealth, RuleRunnerInactivity, RuleHighFailureRate
type Rule struct{ ID, UserID uint64; TeamID *uint64; Type RuleType; Threshold *decimal.Decimal; Channel string; Enabled bool; CreatedAt, UpdatedAt time.Time }
func InsightTypes(t RuleType) []insight.Type
func ThresholdApplies(t RuleType, it insight.Type) bool
// service
func (s *RulesService) Create(ctx context.Context, actorID uint64, in RuleInput) (alert.Rule, error)   // threshold ≥ 0; team membership
func (s *RulesService) List(ctx context.Context, actorID uint64, p httpapi.Page) ([]alert.Rule, int64, error)
func (s *RulesService) Update(ctx context.Context, actorID, id uint64, in RuleInput) (alert.Rule, error)
func (s *RulesService) Delete(ctx context.Context, actorID, id uint64) error
type RuleInput struct{ Type alert.RuleType; TeamID *uint64; Threshold *decimal.Decimal; Enabled *bool }
```
- [ ] **Step 1: Failing tests:** unit `TestInsightTypes_Mapping`, `TestThresholdApplies`; integration `TestRules_CRUD_Own`, `TestRules_OtherUsersRule404`, `TestRules_TeamNotMember404`, `TestRules_NegativeThreshold422`, `TestRules_UnknownType422`.
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement. **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(alerts): alert rule schema and CRUD`.

### Task 3: Evaluator and scheduler task

**Files:**
- Create: `internal/services/alerts/evaluator.go`, `evaluator_integration_test.go`
- Modify: `cmd/synchronizer/wire.go`: `Task{Name:"alerts", After:"insights", Run: evaluator.Run}` and the mailer from `email.FromConfig`

**Interfaces:**
```go
type Evaluator struct{ db *gorm.DB; access *access.Service; mailer email.Mailer; baseURL string; now func() time.Time; log *slog.Logger }
type EvalResult struct{ UsersNotified, Deliveries, SendFailures int }
func (e *Evaluator) Run(ctx context.Context) error
func (e *Evaluator) Evaluate(ctx context.Context) (EvalResult, error)
```
Algorithm:
1. Load the enabled rules.
2. For each rule: runner scope = `VisibleRunnerIDs(user)`, intersected with that team's runners if `team_id` is set. Skip the rule if the user is no longer a member.
3. Candidates = open insights with `runner_id ∈ scope`, `type ∈ InsightTypes(rule.Type)`, a threshold that passes, and no `alert_deliveries(rule, insight)` row.
4. Group (rule, insight) pairs by user, deduplicating insights within a user, and render one digest per user.
5. `Send`. On success, insert every pair into `alert_deliveries` in one tx with `INSERT IGNORE`. On failure, log and count the failure, and insert nothing.

- [ ] **Step 1: Failing integration tests** (`emailtest.RecordingMailer`): `TestEvaluate_SendsDigestOnce` (a second Evaluate sends nothing), `TestEvaluate_TwoRulesOneDigest`, `TestEvaluate_ThresholdFilters` (high_failure_rate value 30, threshold 40 → none), `TestEvaluate_RuleTeamNoLongerMember_Skipped`, `TestEvaluate_SendFailure_NoDeliveryRows_RetriedNextRun`, `TestEvaluate_DisabledRule`, `TestEvaluate_ReopenedInsightAlertsAgain` (a new insight row → a new email).
- [ ] **Step 2:** Run → FAIL. **Step 3:** Implement and wire. **Step 4:** `go test -tags "integration testauth" ./...` → PASS.
- [ ] **Step 5:** Commit `feat(alerts): evaluate insights against rules and email digests`. Tick the Alerts & Notifications items in `../todo.md`.
