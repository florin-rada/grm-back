package gitlabx

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	gl "gitlab.com/gitlab-org/api/client-go/v2"
)

func TestRunnerFromDetails_NilContactedAt(t *testing.T) {
	rd := &gl.RunnerDetails{ID: 7, Description: "d", TagList: []string{"a", "b"}, Paused: true}
	r := RunnerFromDetails("https://gl.example.com/api/v4", rd)
	require.Nil(t, r.ContactedAt)
	require.Equal(t, int64(7), r.GitlabRunnerID)
	require.Equal(t, "https://gl.example.com/api/v4", r.InstanceURL)
	require.True(t, r.Paused)
	require.Equal(t, []string{"a", "b"}, r.Tags)
	rd.TagList[0] = "x"
	require.Equal(t, "a", r.Tags[0], "tags are copied")
}

func TestRunnerFromDetails_ContactedAtAndEmptyTags(t *testing.T) {
	now := time.Now()
	r := RunnerFromDetails("u", &gl.RunnerDetails{ContactedAt: &now})
	require.NotNil(t, r.ContactedAt)
	require.True(t, now.Equal(*r.ContactedAt))
	require.NotNil(t, r.Tags)
	require.Empty(t, r.Tags)
}
