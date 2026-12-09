package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func ctxFor(query string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/?"+query, nil)
	return c
}

func TestParsePage(t *testing.T) {
	p, err := httpapi.ParsePage(ctxFor(""))
	require.NoError(t, err)
	require.Equal(t, httpapi.Page{Page: 1, PerPage: 25}, p)

	p, err = httpapi.ParsePage(ctxFor("page=3&per_page=10"))
	require.NoError(t, err)
	require.Equal(t, 20, p.Offset())

	for _, q := range []string{"per_page=101", "page=0", "per_page=0", "page=x"} {
		_, err = httpapi.ParsePage(ctxFor(q))
		require.ErrorIs(t, err, apperr.ErrValidation, q)
	}
}

func TestParseID(t *testing.T) {
	for _, v := range []string{"0", "abc", "-1"} {
		c := ctxFor("")
		c.Params = gin.Params{{Key: "id", Value: v}}
		_, err := httpapi.ParseID(c, "id")
		require.ErrorIs(t, err, apperr.ErrValidation, v)
	}
	c := ctxFor("")
	c.Params = gin.Params{{Key: "id", Value: "7"}}
	id, err := httpapi.ParseID(c, "id")
	require.NoError(t, err)
	require.Equal(t, uint64(7), id)
}

func TestParseFilter(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	f, err := httpapi.ParseFilter(ctxFor(""), now)
	require.NoError(t, err)
	require.Equal(t, now, f.To)
	require.Equal(t, now.AddDate(0, 0, -30), f.From)
	require.Equal(t, report.BucketDay, f.Bucket)

	f, err = httpapi.ParseFilter(ctxFor("runner_id=1,2&runner_id=3&tag=a&tag=b,c&team_id=5&bucket=week&from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z"), now)
	require.NoError(t, err)
	require.Equal(t, []uint64{1, 2, 3}, f.RunnerIDs)
	require.Equal(t, []uint64{5}, f.TeamIDs)
	require.Equal(t, []string{"a", "b", "c"}, f.Tags)
	require.Equal(t, report.BucketWeek, f.Bucket)

	for _, q := range []string{
		"from=2026-12-03T00:00:00Z&to=2026-12-02T00:00:00Z",
		"bucket=year",
		"runner_id=x",
		"from=yesterday",
	} {
		_, err = httpapi.ParseFilter(ctxFor(q), now)
		require.ErrorIs(t, err, apperr.ErrValidation, q)
	}
}
