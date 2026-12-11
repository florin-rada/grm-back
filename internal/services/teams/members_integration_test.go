//go:build integration

package teams_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/offers"
	"github.com/florin-rada/grm-back/internal/services/teams"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func newSvc(db *gorm.DB) *teams.Service {
	return teams.NewService(teams.NewRepository(db), access.NewService(access.NewRepository(db)), offers.NewRepository(db))
}

func TestAddMember_ByEmail(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, u := testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	s := newSvc(db)
	ctx := context.Background()

	mv, err := s.AddMember(ctx, owner.ID, tm.ID, "  "+u.Email+" ", team.RoleAdmin)
	require.NoError(t, err)
	require.Equal(t, u.ID, mv.UserID)
	require.Equal(t, u.Email, mv.Email)
	require.Equal(t, team.RoleAdmin, mv.Role)

	_, err = s.AddMember(ctx, owner.ID, tm.ID, u.Email, team.RoleMember)
	require.ErrorIs(t, err, apperr.ErrConflict)

	items, total, err := s.ListMembers(ctx, u.ID, tm.ID, httpPage(1, 10))
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, items, 2)
}

func TestAddMember_UnknownEmail404(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner := testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	_, err := newSvc(db).AddMember(context.Background(), owner.ID, tm.ID, "nobody@example.com", team.RoleMember)
	require.ErrorIs(t, err, apperr.ErrNotFound)
}

func TestAddMember_PersonalTeam409(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, u := testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner, func(x *team.Team) { x.IsPersonal = true })
	_, err := newSvc(db).AddMember(context.Background(), owner.ID, tm.ID, u.Email, team.RoleMember)
	require.ErrorIs(t, err, apperr.ErrConflict)
}

func TestAddMember_MemberActor403(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, m, u := testutil.User(t, db), testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, m, team.RoleMember)
	_, err := newSvc(db).AddMember(context.Background(), m.ID, tm.ID, u.Email, team.RoleMember)
	require.ErrorIs(t, err, apperr.ErrForbidden)
}

func TestChangeRole_AdminCannotPromoteToOwner403(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, a, m := testutil.User(t, db), testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, a, team.RoleAdmin)
	testutil.Member(t, db, tm, m, team.RoleMember)
	s := newSvc(db)
	ctx := context.Background()

	require.ErrorIs(t, s.ChangeRole(ctx, a.ID, tm.ID, m.ID, team.RoleOwner), apperr.ErrForbidden)
	require.NoError(t, s.ChangeRole(ctx, a.ID, tm.ID, m.ID, team.RoleAdmin))
	require.ErrorIs(t, s.ChangeRole(ctx, a.ID, tm.ID, owner.ID, team.RoleMember), apperr.ErrConflict)
	require.ErrorIs(t, s.ChangeRole(ctx, owner.ID, tm.ID, owner.ID, team.RoleAdmin), apperr.ErrConflict)
}

func TestTransferOwnership_SingleOwnerInvariant(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, a := testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, a, team.RoleAdmin)

	require.NoError(t, newSvc(db).ChangeRole(context.Background(), owner.ID, tm.ID, a.ID, team.RoleOwner))

	var owners []team.Member
	require.NoError(t, db.Where("team_id = ? AND role = ?", tm.ID, team.RoleOwner).Find(&owners).Error)
	require.Len(t, owners, 1)
	require.Equal(t, a.ID, owners[0].UserID)
	var old team.Member
	require.NoError(t, db.Where("team_id = ? AND user_id = ?", tm.ID, owner.ID).Take(&old).Error)
	require.Equal(t, team.RoleAdmin, old.Role)
	var got team.Team
	require.NoError(t, db.First(&got, tm.ID).Error)
	require.Equal(t, a.ID, got.OwnerID)
}

func TestRemoveMember_Owner409(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, a := testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, a, team.RoleAdmin)
	s := newSvc(db)
	ctx := context.Background()
	require.ErrorIs(t, s.RemoveMember(ctx, a.ID, tm.ID, owner.ID), apperr.ErrConflict)
	require.ErrorIs(t, s.RemoveMember(ctx, owner.ID, tm.ID, owner.ID), apperr.ErrConflict)
}

func TestRemoveMember_SelfAllowed(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, m, o := testutil.User(t, db), testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, m, team.RoleMember)
	testutil.Member(t, db, tm, o, team.RoleMember)
	s := newSvc(db)
	ctx := context.Background()

	require.ErrorIs(t, s.RemoveMember(ctx, m.ID, tm.ID, o.ID), apperr.ErrForbidden)
	require.NoError(t, s.RemoveMember(ctx, m.ID, tm.ID, m.ID))
	_, err := s.Get(ctx, m.ID, tm.ID)
	require.ErrorIs(t, err, apperr.ErrNotFound)
}

func TestRemoveMember_AdminCannotRemoveAdmin(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, a1, a2 := testutil.User(t, db), testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, a1, team.RoleAdmin)
	testutil.Member(t, db, tm, a2, team.RoleAdmin)
	s := newSvc(db)
	ctx := context.Background()
	require.ErrorIs(t, s.RemoveMember(ctx, a1.ID, tm.ID, a2.ID), apperr.ErrForbidden)
	require.NoError(t, s.RemoveMember(ctx, owner.ID, tm.ID, a2.ID))
}

func TestRemoveMember_ClearsSyncUser(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, u := testutil.User(t, db), testutil.User(t, db)
	tm, other := testutil.Team(t, db, owner), testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, u, team.RoleMember)
	testutil.Member(t, db, other, u, team.RoleMember)
	mk := func() runner.Runner {
		return testutil.Runner(t, db, owner, func(r *runner.Runner) { r.SyncUserID = &u.ID })
	}
	solo, shared := mk(), mk()
	testutil.Assign(t, db, tm, solo, false)
	testutil.Assign(t, db, tm, shared, false)
	testutil.Assign(t, db, other, shared, false)

	require.NoError(t, newSvc(db).RemoveMember(context.Background(), owner.ID, tm.ID, u.ID))

	var got runner.Runner
	require.NoError(t, db.First(&got, solo.ID).Error)
	require.Nil(t, got.SyncUserID)
	got = runner.Runner{} // First adds the primary key of a populated dest to the query
	require.NoError(t, db.First(&got, shared.ID).Error)
	require.NotNil(t, got.SyncUserID, "user still belongs to another team with the runner")
}

func httpPage(page, per int) httpapi.Page { return httpapi.Page{Page: page, PerPage: per} }

// An admin must not demote a fellow admin (they could then remove them);
// stepping down themselves and the owner doing it are allowed.
func TestChangeRole_AdminCannotDemoteOtherAdmin403(t *testing.T) {
	db := testutil.NewDB(t).Public
	owner, a, b := testutil.User(t, db), testutil.User(t, db), testutil.User(t, db)
	tm := testutil.Team(t, db, owner)
	testutil.Member(t, db, tm, a, team.RoleAdmin)
	testutil.Member(t, db, tm, b, team.RoleAdmin)
	s := newSvc(db)
	ctx := context.Background()

	require.ErrorIs(t, s.ChangeRole(ctx, a.ID, tm.ID, b.ID, team.RoleMember), apperr.ErrForbidden)
	var still team.Member
	require.NoError(t, db.Where("team_id = ? AND user_id = ?", tm.ID, b.ID).First(&still).Error)
	require.Equal(t, team.RoleAdmin, still.Role)

	require.NoError(t, s.ChangeRole(ctx, a.ID, tm.ID, a.ID, team.RoleMember))     // self step-down
	require.NoError(t, s.ChangeRole(ctx, owner.ID, tm.ID, b.ID, team.RoleMember)) // owner may
}
