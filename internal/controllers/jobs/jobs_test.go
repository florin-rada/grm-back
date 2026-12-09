package jobs_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	jobsctl "github.com/florin-rada/grm-back/internal/controllers/jobs"
)

func ctx(q string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/x?"+q, nil)
	return c
}

func TestParseSearchArgs(t *testing.T) {
	a, err := jobsctl.ParseSearchArgs(ctx("status=success&status=failed,running&order=asc&pipeline_id=7&created_from=2026-12-01T00:00:00Z&name=a%25"))
	require.NoError(t, err)
	require.Equal(t, []string{"success", "failed", "running"}, a.Statuses)
	require.Equal(t, "asc", a.Order)
	require.EqualValues(t, 7, a.PipelineID)
	require.Equal(t, "a%", a.Name)
	require.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), *a.CreatedFrom)

	a, err = jobsctl.ParseSearchArgs(ctx(""))
	require.NoError(t, err)
	require.Equal(t, "desc", a.Order)

	for _, bad := range []string{"order=up", "pipeline_id=0", "project_id=x", "started_to=yesterday",
		"created_from=2026-12-02T00:00:00Z&created_to=2026-12-01T00:00:00Z", "finished_from=2026-12-01T00:00:00Z&finished_to=2026-12-01T00:00:00Z"} {
		_, err = jobsctl.ParseSearchArgs(ctx(bad))
		require.Error(t, err, bad)
	}
}
