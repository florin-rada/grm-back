package users

import (
	"context"
	"errors"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
)

// Repository persists users and their personal teams.
type Repository struct{ db *gorm.DB }

func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

func (r *Repository) first(ctx context.Context, what string, query string, arg any) (*user.User, error) {
	var u user.User
	err := r.db.WithContext(ctx).Where(query, arg).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperr.Wrap(apperr.ErrNotFound, "user not found by "+what, err)
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (r *Repository) FindByID(ctx context.Context, id uint64) (*user.User, error) {
	return r.first(ctx, "id", "id = ?", id)
}

func (r *Repository) FindByKeycloakSub(ctx context.Context, sub string) (*user.User, error) {
	return r.first(ctx, "keycloak sub", "keycloak_sub = ?", sub)
}

func (r *Repository) FindByGitlabID(ctx context.Context, id int64) (*user.User, error) {
	return r.first(ctx, "gitlab id", "gitlab_user_id = ?", id)
}

func (r *Repository) FindByEmail(ctx context.Context, email string) (*user.User, error) {
	return r.first(ctx, "email", "email = ?", email)
}

// UpdateIdentity updates username, full_name, keycloak_sub and gitlab_user_id.
func (r *Repository) UpdateIdentity(ctx context.Context, u *user.User) error {
	return r.db.WithContext(ctx).Model(&user.User{}).Where("id = ?", u.ID).
		Select("Username", "FullName", "KeycloakSub", "GitlabUserID").Updates(u).Error
}

// CreateWithPersonalTeam inserts the user, their personal team and the owner
// membership in one transaction.
func (r *Repository) CreateWithPersonalTeam(ctx context.Context, u *user.User) (team.Team, error) {
	var tm team.Team
	err := database.WithTx(ctx, r.db, func(tx *gorm.DB) error {
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		tm = team.Team{Name: personalTeamName(u.Username), IsPersonal: true, OwnerID: u.ID}
		if err := tx.Create(&tm).Error; err != nil {
			return err
		}
		return tx.Create(&team.Member{TeamID: tm.ID, UserID: u.ID, Role: team.RoleOwner}).Error
	})
	if err != nil {
		return team.Team{}, err
	}
	return tm, nil
}

// IsDuplicateKey reports whether err is a MySQL duplicate-entry error (1062).
func IsDuplicateKey(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// teamNameMax is the length of teams.name (VARCHAR(100), counted in characters).
const teamNameMax = 100

// personalTeamName is "<username> (personal)", with the username cut on a rune
// boundary so the name fits teams.name (usernames may be up to 255 chars).
func personalTeamName(username string) string {
	const suffix = " (personal)"
	r := []rune(username)
	if max := teamNameMax - len(suffix); len(r) > max {
		r = r[:max]
	}
	return string(r) + suffix
}
