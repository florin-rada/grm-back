package gitlabx

import (
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v2"

	"github.com/florin-rada/grm-back/internal/models/runner"
)

// RunnerFromDetails maps GitLab runner details to a runner row for the
// instance. Only GitLab-owned attributes are set; local fields (sync user,
// registered_by, ...) are left zero. A nil ContactedAt stays nil and the tags
// are copied (never nil).
func RunnerFromDetails(instanceURL string, rd *gl.RunnerDetails) runner.Runner {
	var contacted *time.Time
	if rd.ContactedAt != nil {
		t := *rd.ContactedAt
		contacted = &t
	}
	tags := make([]string, len(rd.TagList))
	copy(tags, rd.TagList)
	return runner.Runner{
		InstanceURL:    instanceURL,
		GitlabRunnerID: rd.ID,
		Description:    rd.Description,
		Active:         rd.Active,
		Paused:         rd.Paused,
		Online:         rd.Online,
		Status:         rd.Status,
		RunnerType:     rd.RunnerType,
		RunUntagged:    rd.RunUntagged,
		GitlabIsShared: rd.IsShared,
		Platform:       rd.Platform,
		Locked:         rd.Locked,
		MaximumTimeout: rd.MaximumTimeout,
		ContactedAt:    contacted,
		Tags:           tags,
	}
}
