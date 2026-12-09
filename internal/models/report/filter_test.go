package report_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/report"
)

func TestBucket_Truncate(t *testing.T) {
	in := time.Date(2026, 12, 9, 15, 4, 0, 0, time.UTC) // Wednesday
	require.Equal(t, time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC), report.BucketHour.Truncate(in))
	require.Equal(t, time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), report.BucketDay.Truncate(in))
	require.Equal(t, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), report.BucketWeek.Truncate(in))
	require.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), report.BucketMonth.Truncate(in))
	sun := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	require.Equal(t, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), report.BucketWeek.Truncate(sun))
}

func TestParseBucket(t *testing.T) {
	b, err := report.ParseBucket("week")
	require.NoError(t, err)
	require.Equal(t, report.BucketWeek, b)
	_, err = report.ParseBucket("year")
	require.ErrorIs(t, err, apperr.ErrValidation)
}

func TestFilter_Validate(t *testing.T) {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	require.Error(t, report.Filter{From: from, To: from}.Validate())
	require.ErrorIs(t, report.Filter{From: from, To: from.AddDate(0, 0, 367)}.Validate(), apperr.ErrValidation)
	require.NoError(t, report.Filter{From: from, To: from.AddDate(0, 0, 30)}.Validate())
	require.NoError(t, report.Filter{From: from, To: from.Add(report.MaxRange)}.Validate())
}
