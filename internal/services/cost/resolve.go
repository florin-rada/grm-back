// Package cost resolves and computes job costs (see
// docs/adr/0010-cost-model-and-calculation.md).
package cost

import (
	"slices"

	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/services/reports"
)

// Resolve picks the cost model that prices the runner's jobs. Candidates are
// the global models and the models of teams the runner is assigned to (per_team,
// per_runner for this runner, per_tag for one of its tags). The most specific
// level present wins (runner > tag > team > global); within a level the highest
// rate wins and a tie goes to the lowest id. The bool is false when no model
// applies.
func Resolve(meta reports.RunnerMeta, models []costmodel.CostModel) (costmodel.CostModel, bool) {
	var best costmodel.CostModel
	bestLevel := 0
	found := false
	for _, m := range models {
		level := levelOf(meta, m)
		if level == 0 {
			continue
		}
		switch {
		case !found || level > bestLevel:
		case level < bestLevel:
			continue
		default:
			if c := m.Rate.Cmp(best.Rate); c < 0 || (c == 0 && m.ID > best.ID) {
				continue
			}
		}
		best, bestLevel, found = m, level, true
	}
	return best, found
}

// levelOf returns the specificity of m for the runner (4 runner, 3 tag,
// 2 team, 1 global), or 0 when m does not apply.
func levelOf(meta reports.RunnerMeta, m costmodel.CostModel) int {
	if m.Type == costmodel.TypeGlobal {
		return 1
	}
	if m.TeamID == nil || !slices.Contains(meta.TeamIDs, *m.TeamID) {
		return 0
	}
	switch m.Type {
	case costmodel.TypePerTeam:
		return 2
	case costmodel.TypePerTag:
		if m.Tag != nil && slices.Contains(meta.Tags, *m.Tag) {
			return 3
		}
	case costmodel.TypePerRunner:
		if m.RunnerID != nil && *m.RunnerID == meta.Runner.ID {
			return 4
		}
	}
	return 0
}
