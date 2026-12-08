package cost

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

func u(v uint64) *uint64 { return &v }
func s(v string) *string { return &v }

func rate(v string) decimal.Decimal { return decimal.RequireFromString(v) }

func glob(id uint64, r string) costmodel.CostModel {
	return costmodel.CostModel{ID: id, Type: costmodel.TypeGlobal, Rate: rate(r), Currency: "USD"}
}
func team(id, teamID uint64, r string) costmodel.CostModel {
	return costmodel.CostModel{ID: id, Type: costmodel.TypePerTeam, TeamID: u(teamID), Rate: rate(r), Currency: "USD"}
}
func tag(id, teamID uint64, t, r string) costmodel.CostModel {
	return costmodel.CostModel{ID: id, Type: costmodel.TypePerTag, TeamID: u(teamID), Tag: s(t), Rate: rate(r), Currency: "USD"}
}
func run(id, teamID, runnerID uint64, r string) costmodel.CostModel {
	return costmodel.CostModel{ID: id, Type: costmodel.TypePerRunner, TeamID: u(teamID), RunnerID: u(runnerID), Rate: rate(r), Currency: "USD"}
}

func TestResolve(t *testing.T) {
	meta := reports.RunnerMeta{Runner: runner.Runner{ID: 7}, TeamIDs: []uint64{1, 2}, Tags: []string{"docker", "linux"}}
	tests := []struct {
		name   string
		models []costmodel.CostModel
		wantID uint64
		wantOK bool
	}{
		{"no candidates", nil, 0, false},
		{"only global", []costmodel.CostModel{glob(1, "1")}, 1, true},
		{"team beats global", []costmodel.CostModel{glob(1, "9"), team(2, 1, "1")}, 2, true},
		{"tag beats team", []costmodel.CostModel{team(1, 1, "9"), tag(2, 1, "docker", "1")}, 2, true},
		{"runner beats tag", []costmodel.CostModel{tag(1, 1, "docker", "9"), run(2, 1, 7, "1")}, 2, true},
		{"runner beats everything", []costmodel.CostModel{glob(1, "9"), team(2, 1, "9"), tag(3, 1, "docker", "9"), run(4, 2, 7, "0.5")}, 4, true},
		{"two tags matching higher rate", []costmodel.CostModel{tag(1, 1, "docker", "1"), tag(2, 1, "linux", "3")}, 2, true},
		{"equal rates lower id", []costmodel.CostModel{tag(5, 1, "docker", "2"), tag(3, 1, "linux", "2.000000")}, 3, true},
		{"two teams per_team higher rate", []costmodel.CostModel{team(1, 1, "1"), team(2, 2, "2")}, 2, true},
		{"team not in TeamIDs ignored", []costmodel.CostModel{team(1, 3, "9")}, 0, false},
		{"tag not on runner ignored", []costmodel.CostModel{tag(1, 1, "windows", "9")}, 0, false},
		{"other runner ignored", []costmodel.CostModel{run(1, 1, 8, "9")}, 0, false},
		{"per_runner of foreign team ignored", []costmodel.CostModel{run(1, 3, 7, "9"), glob(2, "1")}, 2, true},
		{"global with zero rate still chosen", []costmodel.CostModel{glob(1, "0")}, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Resolve(meta, tt.models)
			require.Equal(t, tt.wantOK, ok)
			require.Equal(t, tt.wantID, got.ID)
		})
	}
}

func TestResolve_IgnoresModelsOfOtherTeams(t *testing.T) {
	meta := reports.RunnerMeta{Runner: runner.Runner{ID: 7}, TeamIDs: []uint64{1}, Tags: []string{"docker"}}
	models := []costmodel.CostModel{
		team(1, 2, "100"), tag(2, 2, "docker", "100"), run(3, 2, 7, "100"),
		team(4, 1, "1"),
	}
	got, ok := Resolve(meta, models)
	require.True(t, ok)
	require.EqualValues(t, 4, got.ID)
}
