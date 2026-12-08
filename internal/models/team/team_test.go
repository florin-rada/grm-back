package team_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/team"
)

func TestTeam_JSONShape(t *testing.T) {
	b, err := json.Marshal(team.Team{ID: 1, Name: "n", Description: "d", OwnerID: 2, IsPersonal: true})
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	for _, k := range []string{"id", "name", "description", "owner_id", "is_personal", "created_at", "updated_at"} {
		require.Contains(t, m, k)
	}
	require.Len(t, m, 7)
}
