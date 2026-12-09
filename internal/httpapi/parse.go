package httpapi

import (
	"strconv"
	"strings"
	"time"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/gin-gonic/gin"
)

const (
	defaultPerPage = 25
	maxPerPage     = 100
	defaultWindow  = 30 * 24 * time.Hour
)

// Page is a 1-based page request.
type Page struct{ Page, PerPage int }

// Offset is the number of rows to skip.
func (p Page) Offset() int { return (p.Page - 1) * p.PerPage }

// ParsePage reads page and per_page (defaults 1 and 25, per_page at most 100).
func ParsePage(c *gin.Context) (Page, error) {
	p := Page{Page: 1, PerPage: defaultPerPage}
	if s := c.Query("page"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return Page{}, apperr.Validation("page must be a positive integer")
		}
		p.Page = n
	}
	if s := c.Query("per_page"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxPerPage {
			return Page{}, apperr.Validation("per_page must be between 1 and 100")
		}
		p.PerPage = n
	}
	return p, nil
}

// ParseID reads a positive integer path parameter.
func ParseID(c *gin.Context, param string) (uint64, error) {
	id, err := strconv.ParseUint(c.Param(param), 10, 64)
	if err != nil || id == 0 {
		return 0, apperr.Validation(param + " must be a positive integer")
	}
	return id, nil
}

// ParseFilter builds a validated report.Filter from the query string.
func ParseFilter(c *gin.Context, now time.Time) (report.Filter, error) {
	var f report.Filter
	f.To = now
	if s := c.Query("to"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return f, apperr.Validation("to must be an RFC 3339 timestamp")
		}
		f.To = t.UTC()
	}
	f.From = f.To.Add(-defaultWindow)
	if s := c.Query("from"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return f, apperr.Validation("from must be an RFC 3339 timestamp")
		}
		f.From = t.UTC()
	}

	var err error
	if f.TeamIDs, err = idList(c, "team_id"); err != nil {
		return f, err
	}
	if f.RunnerIDs, err = idList(c, "runner_id"); err != nil {
		return f, err
	}
	if f.ProjectIDs, err = idList(c, "project_id"); err != nil {
		return f, err
	}
	f.Tags = strList(c, "tag")
	f.Statuses = strList(c, "status")
	f.Branches = strList(c, "branch")
	f.Names = strList(c, "name")

	b := c.Query("bucket")
	if b == "" {
		b = string(report.BucketDay)
	}
	if f.Bucket, err = report.ParseBucket(b); err != nil {
		return f, err
	}
	if err := f.Validate(); err != nil {
		return f, err
	}
	return f, nil
}

func strList(c *gin.Context, key string) []string {
	var out []string
	for _, v := range c.QueryArray(key) {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func idList(c *gin.Context, key string) ([]uint64, error) {
	var out []uint64
	for _, s := range strList(c, key) {
		id, err := strconv.ParseUint(s, 10, 64)
		if err != nil || id == 0 {
			return nil, apperr.Validation(key + " must be positive integers")
		}
		out = append(out, id)
	}
	return out, nil
}
