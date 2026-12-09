package export

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/report"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/cost"
	svc "github.com/florin-rada/grm-back/internal/services/export"
)

// failingService streams n rows, then fails.
type failingService struct{ n int }

func (f failingService) CountJobs(context.Context, uint64, report.Filter) (int64, []uint64, error) {
	return int64(f.n), []uint64{1}, nil
}

func (f failingService) StreamJobs(_ context.Context, _ []uint64, _ report.Filter, each func(svc.JobRow) error) error {
	for i := 0; i < f.n; i++ {
		if err := each(svc.JobRow{ID: uint64(i + 1), Name: "job"}); err != nil {
			return err
		}
	}
	return errors.New("db went away")
}

func (failingService) CheckCap(int64) error { return nil }

type noCalc struct{}

func (noCalc) Breakdown(context.Context, uint64, report.Filter, string) (cost.CostReport, error) {
	return cost.CostReport{}, nil
}

// newEngine has no Recovery middleware: a panic in the handler fails the test.
func newEngine(s service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	e := gin.New()
	g := e.Group("/", func(c *gin.Context) { httpapi.SetCurrentUser(c, &user.User{ID: 1}) })
	New(s, noCalc{}).Register(g, g)
	return e
}

func TestExport_MidStreamError_ClientSeesTruncation(t *testing.T) {
	srv := httptest.NewServer(newEngine(failingService{n: 2 * flushEvery}))
	defer srv.Close()
	for _, path := range []string{"/export/jobs.csv", "/export/jobs.json"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			continue // dropped before the headers were flushed: also a failure
		}
		_, err = io.ReadAll(resp.Body)
		resp.Body.Close()
		require.Error(t, err, "%s: a truncated export must not read as complete", path)
	}
}

func TestExport_MidStreamError_UnhijackableWriterDoesNotPanic(t *testing.T) {
	e := newEngine(failingService{n: 3})
	for _, path := range []string{"/export/jobs.csv", "/export/jobs.json"} {
		rec := httptest.NewRecorder()
		require.NotPanics(t, func() { e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil)) })
		require.False(t, strings.HasSuffix(rec.Body.String(), "]"), "%s: no closing bracket after an error", path)
	}
}
