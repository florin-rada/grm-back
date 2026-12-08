package access_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
)

type fakeStore struct {
	teamRole  team.Role
	teamFound bool
	runRole   team.Role
	runFound  bool
}

func (f fakeStore) TeamRole(context.Context, uint64, uint64) (team.Role, bool, error) {
	return f.teamRole, f.teamFound, nil
}
func (f fakeStore) BestRunnerRole(context.Context, uint64, uint64) (team.Role, bool, error) {
	return f.runRole, f.runFound, nil
}
func (f fakeStore) VisibleRunnerIDs(context.Context, uint64) ([]uint64, error) {
	return []uint64{1, 2}, nil
}
func (f fakeStore) IsAdmin(context.Context, uint64) (bool, error) { return true, nil }

func TestRequire_Table(t *testing.T) {
	roles := []struct {
		name  string
		store fakeStore
	}{
		{"not member", fakeStore{}},
		{"member", fakeStore{teamRole: team.RoleMember, teamFound: true, runRole: team.RoleMember, runFound: true}},
		{"admin", fakeStore{teamRole: team.RoleAdmin, teamFound: true, runRole: team.RoleAdmin, runFound: true}},
		{"owner", fakeStore{teamRole: team.RoleOwner, teamFound: true, runRole: team.RoleOwner, runFound: true}},
	}
	mins := []team.Role{team.RoleMember, team.RoleAdmin, team.RoleOwner}
	// expected[role][min]
	expected := map[string][]error{
		"not member": {apperr.ErrNotFound, apperr.ErrNotFound, apperr.ErrNotFound},
		"member":     {nil, apperr.ErrForbidden, apperr.ErrForbidden},
		"admin":      {nil, nil, apperr.ErrForbidden},
		"owner":      {nil, nil, nil},
	}
	for _, r := range roles {
		for i, min := range mins {
			t.Run(r.name+"/"+string(min), func(t *testing.T) {
				s := access.NewService(r.store)
				want := expected[r.name][i]
				for name, err := range map[string]error{
					"Require":       s.Require(context.Background(), 1, 1, min),
					"RequireRunner": s.RequireRunner(context.Background(), 1, 1, min),
				} {
					if want == nil {
						require.NoError(t, err, name)
					} else {
						require.ErrorIs(t, err, want, name)
					}
				}
			})
		}
	}
}

func TestRole_NotMemberMessages(t *testing.T) {
	s := access.NewService(fakeStore{})
	_, err := s.Role(context.Background(), 1, 1)
	require.ErrorIs(t, err, apperr.ErrNotFound)
	require.Equal(t, "team not found", err.Error())
	err = s.RequireRunner(context.Background(), 1, 1, team.RoleMember)
	require.Equal(t, "runner not found", err.Error())
}

func TestRequireTeamRole_NotMemberIs404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ran := false
	r := gin.New()
	r.Use(func(c *gin.Context) { httpapi.SetCurrentUser(c, &user.User{ID: 9}) })
	r.GET("/teams/:id", access.RequireTeamRole(access.NewService(fakeStore{}), team.RoleMember, "id"), func(c *gin.Context) {
		ran = true
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/teams/5", nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	require.False(t, ran)
}

func runMW(t *testing.T, store fakeStore, min team.Role, path string) (int, bool, team.Role) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ran := false
	var seen team.Role
	r := gin.New()
	r.Use(func(c *gin.Context) { httpapi.SetCurrentUser(c, &user.User{ID: 9}) })
	r.GET("/teams/:id", access.RequireTeamRole(access.NewService(store), min, "id"), func(c *gin.Context) {
		ran = true
		seen = access.TeamRoleFrom(c)
		c.Status(http.StatusOK)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Code, ran, seen
}

func TestRequireTeamRole_BadID422(t *testing.T) {
	code, ran, _ := runMW(t, fakeStore{teamRole: team.RoleOwner, teamFound: true}, team.RoleMember, "/teams/abc")
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.False(t, ran)
}

func TestRequireTeamRole_RoleTooLow403(t *testing.T) {
	code, ran, _ := runMW(t, fakeStore{teamRole: team.RoleMember, teamFound: true}, team.RoleAdmin, "/teams/5")
	require.Equal(t, http.StatusForbidden, code)
	require.False(t, ran)
}

func TestRequireTeamRole_SuccessSetsRole(t *testing.T) {
	code, ran, seen := runMW(t, fakeStore{teamRole: team.RoleAdmin, teamFound: true}, team.RoleMember, "/teams/5")
	require.Equal(t, http.StatusOK, code)
	require.True(t, ran)
	require.Equal(t, team.RoleAdmin, seen)
}
