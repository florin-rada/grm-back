package reports_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

// captureLogger records the SQL of every statement.
type captureLogger struct {
	logger.Interface
	sql []string
}

func (c *captureLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	s, _ := fc()
	c.sql = append(c.sql, s)
}

// TestTopJobsWeighted_SQLOrdersByCost pins the generated SQL without a
// database: the ORDER BY must be the rate-weighted duration, then id.
func TestTopJobsWeighted_SQLOrdersByCost(t *testing.T) {
	cl := &captureLogger{Interface: logger.Discard}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "postgres://u:p@127.0.0.1:1/x?sslmode=disable"}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true, Logger: cl})
	require.NoError(t, err)

	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	_, err = reports.NewRepository(db).TopJobsWeighted(context.Background(),
		map[uint64]decimal.Decimal{9: decimal.RequireFromString("1"), 4: decimal.RequireFromString("0.1")},
		report.Filter{From: from, To: from.AddDate(0, 0, 1)}, 5)
	require.NoError(t, err)
	require.Len(t, cl.sql, 1)
	sql := cl.sql[0]
	require.Contains(t, sql, "ORDER BY duration * CASE runner_id WHEN 4::bigint THEN '0.1'::numeric WHEN 9::bigint THEN '1'::numeric ELSE 0 END DESC, id DESC LIMIT 5", sql)
	require.Equal(t, 1, strings.Count(sql, "ORDER BY"), sql)
}
