// Package report holds the filter shared by report endpoints and services.
package report

import (
	"time"
)

// Bucket is a time aggregation granularity.
type Bucket string

const (
	BucketHour  Bucket = "hour"
	BucketDay   Bucket = "day"
	BucketWeek  Bucket = "week"
	BucketMonth Bucket = "month"
)

// MaxRange is the longest window a Filter accepts.
const MaxRange = 366 * 24 * time.Hour

// ParseBucket converts s to a Bucket or returns a validation error.
func ParseBucket(s string) (Bucket, error) {
	switch b := Bucket(s); b {
	case BucketHour, BucketDay, BucketWeek, BucketMonth:
		return b, nil
	}
	return "", ErrInvalidBucket
}

// Truncate returns the start of the bucket containing t, in UTC. Weeks start
// on Monday.
func (b Bucket) Truncate(t time.Time) time.Time {
	t = t.UTC()
	switch b {
	case BucketHour:
		return t.Truncate(time.Hour)
	case BucketWeek:
		d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		back := (int(d.Weekday()) + 6) % 7
		return d.AddDate(0, 0, -back)
	case BucketMonth:
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
}

// Filter selects the data a report covers.
type Filter struct {
	From, To   time.Time
	TeamIDs    []uint64
	RunnerIDs  []uint64
	ProjectIDs []uint64
	Tags       []string
	Statuses   []string
	Branches   []string
	Names      []string
	Bucket     Bucket
}

// Validate checks that From < To and the window is at most 366 days.
func (f Filter) Validate() error {
	if !f.From.Before(f.To) {
		return ErrInvalidRange
	}
	if f.To.Sub(f.From) > MaxRange {
		return ErrRangeTooLong
	}
	return nil
}
