// Package reports is the reporting engine: it scopes runners to what a user
// may see, runs one grouped SQL aggregate over jobs and folds the rows in Go.
package reports

import (
	"math"
	"time"

	"github.com/florin-rada/grm-back/internal/models/report"
)

// Stats are the folded totals of a set of aggregate rows.
type Stats struct {
	JobCount           int64            `json:"job_count"`
	DurationSeconds    float64          `json:"duration_seconds"`
	AvgDurationSeconds float64          `json:"avg_duration_seconds"`
	StatusCounts       map[string]int64 `json:"status_counts"`
	FailureRate        float64          `json:"failure_rate"`
}

// SeriesPoint is the Stats of one time bucket.
type SeriesPoint struct {
	BucketStart time.Time `json:"bucket_start"`
	Stats
}

// Breakdown is the Stats of one group (runner, project, tag, ...).
type Breakdown struct {
	Key   string `json:"key"`
	ID    uint64 `json:"id,omitempty"`
	Label string `json:"label"`
	Stats Stats  `json:"stats"`
}

type acc struct {
	jobs, durJobs int64
	dur           float64
	status        map[string]int64
}

func newAcc() *acc { return &acc{status: map[string]int64{}} }

func (a *acc) add(r AggRow) {
	a.jobs += r.JobCount
	a.dur += r.DurationSeconds
	a.durJobs += r.DurationJobCount
	a.status[r.Status] += r.JobCount
}

func (a *acc) stats() Stats {
	s := Stats{JobCount: a.jobs, DurationSeconds: a.dur, StatusCounts: a.status}
	if a.durJobs > 0 {
		s.AvgDurationSeconds = a.dur / float64(a.durJobs)
	}
	failed := a.status["failed"]
	if den := failed + a.status["success"]; den > 0 {
		s.FailureRate = math.Round(float64(failed)/float64(den)*1e4) / 1e4
	}
	return s
}

// FoldStats sums rows into Stats. The average ignores jobs with no duration.
func FoldStats(rows []AggRow) Stats {
	a := newAcc()
	for _, r := range rows {
		a.add(r)
	}
	return a.stats()
}

// NextBucket returns the start of the bucket after the one starting at t.
func NextBucket(b report.Bucket, t time.Time) time.Time {
	switch b {
	case report.BucketHour:
		return t.Add(time.Hour)
	case report.BucketWeek:
		return t.AddDate(0, 0, 7)
	case report.BucketMonth:
		return t.AddDate(0, 1, 0)
	default:
		return t.AddDate(0, 0, 1)
	}
}

// FoldSeries returns one point per bucket in [Truncate(from), to), zero-filled
// where no rows fall.
func FoldSeries(rows []AggRow, from, to time.Time, b report.Bucket) []SeriesPoint {
	byBucket := map[time.Time]*acc{}
	for _, r := range rows {
		k := r.BucketStart.UTC()
		a := byBucket[k]
		if a == nil {
			a = newAcc()
			byBucket[k] = a
		}
		a.add(r)
	}
	pts := []SeriesPoint{}
	for t := b.Truncate(from); t.Before(to); t = NextBucket(b, t) {
		a := byBucket[t]
		if a == nil {
			a = newAcc()
		}
		pts = append(pts, SeriesPoint{BucketStart: t, Stats: a.stats()})
	}
	return pts
}

// FoldBy groups rows under every key the function returns for them.
func FoldBy(rows []AggRow, key func(AggRow) []string) map[string]Stats {
	accs := map[string]*acc{}
	for _, r := range rows {
		for _, k := range key(r) {
			a := accs[k]
			if a == nil {
				a = newAcc()
				accs[k] = a
			}
			a.add(r)
		}
	}
	out := make(map[string]Stats, len(accs))
	for k, a := range accs {
		out[k] = a.stats()
	}
	return out
}
