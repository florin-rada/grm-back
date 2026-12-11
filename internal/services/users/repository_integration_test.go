//go:build integration

package users_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

func TestCreateWithPersonalTeam(t *testing.T) {
	db := testutil.NewDB(t)
	repo := users.NewRepository(db.Public)
	u := &user.User{Email: "a@x.com", Username: "alice"}
	tm, err := repo.CreateWithPersonalTeam(context.Background(), u)
	require.NoError(t, err)
	require.NotZero(t, u.ID)
	require.Equal(t, "alice (personal)", tm.Name)

	var teams []team.Team
	require.NoError(t, db.Public.Where("owner_id = ? AND is_personal", u.ID).Find(&teams).Error)
	require.Len(t, teams, 1)
	var members []team.Member
	require.NoError(t, db.Public.Where("team_id = ?", teams[0].ID).Find(&members).Error)
	require.Len(t, members, 1)
	require.Equal(t, u.ID, members[0].UserID)
	require.Equal(t, team.RoleOwner, members[0].Role)
}

func TestFindByKeycloakSub_NotFound(t *testing.T) {
	db := testutil.NewDB(t)
	_, err := users.NewRepository(db.Public).FindByKeycloakSub(context.Background(), "nope")
	require.ErrorIs(t, err, apperr.ErrNotFound)
}

func TestUniqueEmail(t *testing.T) {
	db := testutil.NewDB(t)
	repo := users.NewRepository(db.Public)
	_, err := repo.CreateWithPersonalTeam(context.Background(), &user.User{Email: "a@x.com", Username: "a"})
	require.NoError(t, err)
	_, err = repo.CreateWithPersonalTeam(context.Background(), &user.User{Email: "a@x.com", Username: "b"})
	require.Error(t, err)
	require.True(t, database.IsUniqueViolation(err))
}

// Emails are case-insensitive: the lower(email) unique index and lookups.
func TestEmailIsCaseInsensitive(t *testing.T) {
	db := testutil.NewDB(t)
	repo := users.NewRepository(db.Public)
	ctx := context.Background()
	_, err := repo.CreateWithPersonalTeam(ctx, &user.User{Email: "Mixed@X.com", Username: "m"})
	require.NoError(t, err)
	_, err = repo.CreateWithPersonalTeam(ctx, &user.User{Email: "mixed@x.COM", Username: "m2"})
	require.True(t, database.IsUniqueViolation(err))
	got, err := repo.FindByEmail(ctx, "MIXED@x.com")
	require.NoError(t, err)
	require.Equal(t, "Mixed@X.com", got.Email)
}
