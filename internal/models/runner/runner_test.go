package runner_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/runner"
)

func TestRunner_JSONShape(t *testing.T) {
	b, err := json.Marshal(runner.Runner{ID: 1, InstanceURL: "u", Tags: []string{"a"}})
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	for _, k := range []string{"id", "instance_url", "gitlab_runner_id", "description", "active", "paused", "online",
		"status", "runner_type", "run_untagged", "gitlab_is_shared", "platform", "locked", "maximum_timeout",
		"contacted_at", "max_concurrent", "sync_active", "sync_user_id", "registered_by", "last_job_id",
		"last_synced_at", "created_at", "updated_at", "tags"} {
		require.Contains(t, m, k)
	}
	require.Len(t, m, 24)
}

func TestRunner_NilTagsMarshalAsEmptyArrayWhenSet(t *testing.T) {
	b, err := json.Marshal(runner.Runner{Tags: []string{}})
	require.NoError(t, err)
	require.Contains(t, string(b), `"tags":[]`)
}
