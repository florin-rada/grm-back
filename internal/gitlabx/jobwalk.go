package gitlabx

import (
	"context"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v2"
)

const walkPerPage = 100

// WalkLimits bounds a job walk. Horizon applies only to a first sync (no
// cursor); a zero Horizon disables it. A MaxPages of zero or less means no cap.
type WalkLimits struct {
	Horizon  time.Time
	MaxPages int
}

// WalkResult is the outcome of WalkNewJobs. Jobs are newest first. HighestID is
// the highest job id seen newer than the cursor, including one beyond the
// horizon (nil when there is no such job: keep the existing cursor). HitPageCap is true
// when the page cap ended the walk while older jobs were left unread.
type WalkResult struct {
	Jobs       []*gl.Job
	HighestID  *int64
	HitPageCap bool
	Pages      int
}

// WalkNewJobs pages through a runner's jobs, newest id first (ADR-0014 step 2).
// It stops at the first job with id <= *lastJobID (that job and older are
// excluded), at the first job created before lim.Horizon (only when lastJobID
// is nil), when there is no next page, or after lim.MaxPages pages.
func WalkNewJobs(ctx context.Context, c *gl.Client, gitlabRunnerID int64, lastJobID *int64, lim WalkLimits) (WalkResult, error) {
	var res WalkResult
	useHorizon := lastJobID == nil && !lim.Horizon.IsZero()
	page := int64(1)
	for {
		opt := &gl.ListRunnerJobsOptions{
			OrderBy:     gl.Ptr("id"),
			Sort:        gl.Ptr("desc"),
			ListOptions: gl.ListOptions{Page: page, PerPage: walkPerPage},
		}
		jobs, resp, err := c.Runners.ListRunnerJobs(gitlabRunnerID, opt, gl.WithContext(ctx))
		if err != nil {
			return res, err
		}
		res.Pages++
		for _, j := range jobs {
			if lastJobID != nil && j.ID <= *lastJobID {
				return res, nil
			}
			// Counted before the horizon check: a first sync of a runner whose
			// jobs are all older than the horizon still sets the cursor, so
			// the next run doesn't fetch the same page again.
			if res.HighestID == nil || j.ID > *res.HighestID {
				id := j.ID
				res.HighestID = &id
			}
			if useHorizon && j.CreatedAt != nil && j.CreatedAt.Before(lim.Horizon) {
				return res, nil
			}
			res.Jobs = append(res.Jobs, j)
		}
		if resp.NextPage == 0 || len(jobs) == 0 {
			return res, nil
		}
		if lim.MaxPages > 0 && res.Pages >= lim.MaxPages {
			res.HitPageCap = true
			return res, nil
		}
		page = resp.NextPage
	}
}
