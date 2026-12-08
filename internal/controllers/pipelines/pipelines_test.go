package pipelines_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	ctl "github.com/florin-rada/grm-back/internal/controllers/pipelines"
)

func ctx(q string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/x?"+q, nil)
	return c
}

func TestParseWindow(t *testing.T) {
	from, to, err := ctl.ParseWindow(ctx("from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z"))
	require.NoError(t, err)
	require.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), *from)
	require.Equal(t, time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), *to)

	from, to, err = ctl.ParseWindow(ctx(""))
	require.NoError(t, err)
	require.Nil(t, from)
	require.Nil(t, to)

	for _, bad := range []string{"from=x", "to=2026-12-01", "from=2026-12-02T00:00:00Z&to=2026-12-01T00:00:00Z"} {
		_, _, err = ctl.ParseWindow(ctx(bad))
		require.Error(t, err, bad)
	}
}
