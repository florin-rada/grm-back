package cost

import (
	"context"
	"errors"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/project"
	teammodel "github.com/florin-rada/grm-back/internal/models/team"
)

// ModelsRepository persists cost models.
type ModelsRepository struct{ db *gorm.DB }

// NewModelsRepository returns a ModelsRepository on the public database.
func NewModelsRepository(db *gorm.DB) *ModelsRepository { return &ModelsRepository{db: db} }

func isDuplicate(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// Create inserts m; BeforeSave sets scope_key. A duplicate scope returns the
// raw MySQL error (see isDuplicate).
func (r *ModelsRepository) Create(ctx context.Context, m *costmodel.CostModel) error {
	return r.db.WithContext(ctx).Create(m).Error
}

// Get returns the model or ErrNotFound.
func (r *ModelsRepository) Get(ctx context.Context, id uint64) (costmodel.CostModel, error) {
	var m costmodel.CostModel
	err := r.db.WithContext(ctx).First(&m, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return m, apperr.Wrap(apperr.ErrNotFound, "cost model not found", nil)
	}
	return m, err
}

// UpdateRate changes only rate and currency (the scope is immutable).
func (r *ModelsRepository) UpdateRate(ctx context.Context, m *costmodel.CostModel) error {
	return r.db.WithContext(ctx).Model(m).
		Updates(map[string]any{"rate": m.Rate, "currency": m.Currency}).Error
}

// Delete removes the model by id.
func (r *ModelsRepository) Delete(ctx context.Context, id uint64) error {
	return r.db.WithContext(ctx).Delete(&costmodel.CostModel{}, id).Error
}

// UserTeamIDs returns the ids of the teams the user belongs to.
func (r *ModelsRepository) UserTeamIDs(ctx context.Context, userID uint64) ([]uint64, error) {
	var ids []uint64
	err := r.db.WithContext(ctx).Model(&teammodel.Member{}).Where("user_id = ?", userID).
		Order("team_id").Pluck("team_id", &ids).Error
	return ids, err
}

// RunnerAssigned reports whether the runner is assigned to the team.
func (r *ModelsRepository) RunnerAssigned(ctx context.Context, teamID, runnerID uint64) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&teammodel.RunnerAssignment{}).
		Where("team_id = ? AND runner_id = ?", teamID, runnerID).Count(&n).Error
	return n > 0, err
}

// List returns the global models and the models of teamIDs, filtered by typ,
// ordered by id.
// List returns the global models and the models of teamIDs. With onlyTeam set
// it returns just that team's models (no globals).
func (r *ModelsRepository) List(ctx context.Context, teamIDs []uint64, onlyTeam *uint64, typ *costmodel.Type, p httpapi.Page) ([]costmodel.CostModel, int64, error) {
	q := r.db.WithContext(ctx).Model(&costmodel.CostModel{})
	if onlyTeam != nil {
		q = q.Where("team_id = ?", *onlyTeam)
	} else {
		q = scopeTeams(q, teamIDs)
	}
	if typ != nil {
		q = q.Where("type = ?", string(*typ))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []costmodel.CostModel
	err := q.Order("id").Limit(p.PerPage).Offset(p.Offset()).Find(&out).Error
	return out, total, err
}

func scopeTeams(q *gorm.DB, teamIDs []uint64) *gorm.DB {
	if len(teamIDs) == 0 {
		return q.Where("type = ?", string(costmodel.TypeGlobal))
	}
	return q.Where("type = ? OR team_id IN ?", string(costmodel.TypeGlobal), teamIDs)
}

// ForRunners returns the global models and the models of teamIDs (globals
// only when teamIDs is empty), ordered by id.
func (r *ModelsRepository) ForRunners(ctx context.Context, teamIDs []uint64) ([]costmodel.CostModel, error) {
	var out []costmodel.CostModel
	err := scopeTeams(r.db.WithContext(ctx).Model(&costmodel.CostModel{}), teamIDs).Order("id").Find(&out).Error
	return out, err
}

// TeamNames returns the names of the given teams by id.
func (r *ModelsRepository) TeamNames(ctx context.Context, ids []uint64) (map[uint64]string, error) {
	out := map[uint64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []teammodel.Team
	if err := r.db.WithContext(ctx).Select("id", "name").Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, t := range rows {
		out[t.ID] = t.Name
	}
	return out, nil
}

// ProjectLabels returns a display label (name, else path) of the given
// projects by id.
func (r *ModelsRepository) ProjectLabels(ctx context.Context, ids []uint64) (map[uint64]string, error) {
	out := map[uint64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []project.Project
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, p := range rows {
		out[p.ID] = p.Name
		if p.Name == "" {
			out[p.ID] = p.PathWithNamespace
		}
	}
	return out, nil
}
