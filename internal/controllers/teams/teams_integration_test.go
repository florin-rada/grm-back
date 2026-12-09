//go:build integration && testauth

package teams_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	teamsctl "github.com/florin-rada/grm-back/internal/controllers/teams"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/runner"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	"github.com/florin-rada/grm-back/internal/services/offers"
	teamssvc "github.com/florin-rada/grm-back/internal/services/teams"
	"github.com/florin-rada/grm-back/internal/services/users"
	"github.com/florin-rada/grm-back/internal/testutil"
)

func TestMain(m *testing.M) { testutil.Main(m) }

type env struct {
	h  http.Handler
	db *gorm.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testutil.NewDB(t)
	cfg := config.GitLab{
		APIURL: "https://gitlab.example.com", ClientID: "id", ClientSecret: "secret",
		AuthURL: "https://gitlab.example.com/oauth/authorize", TokenURL: "https://gitlab.example.com/oauth/token",
		PostLoginRedirect: "https://app.example.com/home",
	}
	sealer, err := crypto.NewSealer(make([]byte, 32))
	require.NoError(t, err)
	creds := credentials.NewRepository(db.Private, sealer)
	oauth := gitlabx.OAuthConfig(cfg)
	factory := gitlabx.NewClientFactory(creds, oauth, nil)
	usersSvc := users.NewService(users.NewRepository(db.Public))
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)
	acc := access.NewService(access.NewRepository(db.Public))

	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{
			auth.NewGitLabController(cfg, oauth, usersSvc, creds, factory),
			teamsctl.New(teamssvc.NewService(teamssvc.NewRepository(db.Public), acc, offers.NewRepository(db.Public)), acc),
		},
	})
	return &env{h: h, db: db.Public}
}

func (e *env) do(t *testing.T, u user.User, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(testutil.LoginAs(t, e.h, u.ID))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

type envelope struct {
	Data json.RawMessage `json:"data"`
	Meta httpapi.Meta    `json:"meta"`
}

func decode(t *testing.T, w *httptest.ResponseRecorder, v any) envelope {
	t.Helper()
	var env envelope
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), w.Body.String())
	if v != nil {
		require.NoError(t, json.Unmarshal(env.Data, v), w.Body.String())
	}
	return env
}

type teamView struct {
	Team struct {
		ID          uint64 `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		IsPersonal  bool   `json:"is_personal"`
	} `json:"team"`
	Role        string `json:"role"`
	MemberCount int64  `json:"member_count"`
	RunnerCount int64  `json:"runner_count"`
}

func TestTeams_CreateListGetUpdateDelete(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)

	w := e.do(t, u, http.MethodPost, "/api/v1/teams", `{"name":"  Core ","description":"d"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var created teamView
	decode(t, w, &created)
	require.Equal(t, "Core", created.Team.Name)
	require.Equal(t, "owner", created.Role)
	require.False(t, created.Team.IsPersonal)
	id := created.Team.ID

	w = e.do(t, u, http.MethodPost, "/api/v1/teams", `{"name":"Core"}`)
	require.Equal(t, http.StatusConflict, w.Code)
	w = e.do(t, u, http.MethodPost, "/api/v1/teams", `{"name":""}`)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code)

	w = e.do(t, u, http.MethodGet, "/api/v1/teams", "")
	require.Equal(t, http.StatusOK, w.Code)
	var list []teamView
	meta := decode(t, w, &list)
	require.EqualValues(t, 1, meta.Meta.Total)
	require.Len(t, list, 1)
	require.Equal(t, id, list[0].Team.ID)
	require.EqualValues(t, 1, list[0].MemberCount)
	require.EqualValues(t, 0, list[0].RunnerCount)

	w = e.do(t, u, http.MethodGet, "/api/v1/teams/"+itoa(id), "")
	require.Equal(t, http.StatusOK, w.Code)
	var got teamView
	decode(t, w, &got)
	require.Equal(t, "Core", got.Team.Name)
	require.Equal(t, "owner", got.Role)

	w = e.do(t, u, http.MethodPut, "/api/v1/teams/"+itoa(id), `{"name":"Platform","description":"new"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	decode(t, w, &got)
	require.Equal(t, "Platform", got.Team.Name)
	require.Equal(t, "new", got.Team.Description)

	w = e.do(t, u, http.MethodDelete, "/api/v1/teams/"+itoa(id), "")
	require.Equal(t, http.StatusNoContent, w.Code)
	w = e.do(t, u, http.MethodGet, "/api/v1/teams/"+itoa(id), "")
	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestTeams_PersonalCannotBeRenamedOrDeleted(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	p := testutil.Team(t, e.db, u, func(tm *team.Team) { tm.IsPersonal = true })

	w := e.do(t, u, http.MethodPut, "/api/v1/teams/"+itoa(p.ID), `{"name":"x"}`)
	require.Equal(t, http.StatusConflict, w.Code)
	w = e.do(t, u, http.MethodDelete, "/api/v1/teams/"+itoa(p.ID), "")
	require.Equal(t, http.StatusConflict, w.Code)
}

func TestTeams_NonMemberGets404(t *testing.T) {
	e := newEnv(t)
	owner, other := testutil.User(t, e.db), testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	for _, c := range []struct{ method, body string }{
		{http.MethodGet, ""},
		{http.MethodPut, `{"name":"x"}`},
		{http.MethodDelete, ""},
	} {
		w := e.do(t, other, c.method, "/api/v1/teams/"+itoa(tm.ID), c.body)
		require.Equal(t, http.StatusNotFound, w.Code, c.method)
	}
}

func TestTeams_MemberCannotUpdate403(t *testing.T) {
	e := newEnv(t)
	owner, member := testutil.User(t, e.db), testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	testutil.Member(t, e.db, tm, member, team.RoleMember)

	w := e.do(t, member, http.MethodPut, "/api/v1/teams/"+itoa(tm.ID), `{"name":"x"}`)
	require.Equal(t, http.StatusForbidden, w.Code)
	w = e.do(t, member, http.MethodDelete, "/api/v1/teams/"+itoa(tm.ID), "")
	require.Equal(t, http.StatusForbidden, w.Code)
	w = e.do(t, member, http.MethodGet, "/api/v1/teams/"+itoa(tm.ID), "")
	require.Equal(t, http.StatusOK, w.Code)
}

func TestTeams_DeleteRemovesOrphanRunnersOnly(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	personal := testutil.Team(t, e.db, u, func(tm *team.Team) { tm.IsPersonal = true })
	tm := testutil.Team(t, e.db, u)
	r1 := testutil.Runner(t, e.db, u)
	r2 := testutil.Runner(t, e.db, u)
	testutil.Assign(t, e.db, tm, r1, false)
	testutil.Assign(t, e.db, tm, r2, false)
	testutil.Assign(t, e.db, personal, r2, false)

	w := e.do(t, u, http.MethodDelete, "/api/v1/teams/"+itoa(tm.ID), "")
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

	var n int64
	require.NoError(t, e.db.Model(&runner.Runner{}).Where("id = ?", r1.ID).Count(&n).Error)
	require.EqualValues(t, 0, n, "orphan runner deleted")
	require.NoError(t, e.db.Model(&runner.Runner{}).Where("id = ?", r2.ID).Count(&n).Error)
	require.EqualValues(t, 1, n, "runner still in another team kept")
}

func itoa(id uint64) string { return strconv.FormatUint(id, 10) }

func TestTeamRunners_Routes(t *testing.T) {
	e := newEnv(t)
	u, stranger := testutil.User(t, e.db), testutil.User(t, e.db)
	a, b := testutil.Team(t, e.db, u), testutil.Team(t, e.db, u)
	r := testutil.Runner(t, e.db, u, func(x *runner.Runner) { x.Tags = []string{"docker"} })
	testutil.Assign(t, e.db, a, r, true)
	base := "/api/v1/teams/" + itoa(b.ID) + "/runners"
	one := base + "/" + itoa(r.ID)

	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, u, http.MethodPost, one, `{}`).Code)
	require.Equal(t, http.StatusNotFound, e.do(t, stranger, http.MethodPost, one, `{"is_shared":true}`).Code)
	w := e.do(t, u, http.MethodPost, one, `{"is_shared":true}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Equal(t, http.StatusConflict, e.do(t, u, http.MethodPost, one, `{"is_shared":true}`).Code)

	w = e.do(t, u, http.MethodGet, base, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var list []struct {
		Runner struct {
			ID   uint64   `json:"id"`
			Tags []string `json:"tags"`
		} `json:"runner"`
		IsShared   bool   `json:"is_shared"`
		AssignedAt string `json:"assigned_at"`
	}
	decode(t, w, &list)
	require.Len(t, list, 1)
	require.Equal(t, r.ID, list[0].Runner.ID)
	require.Equal(t, []string{"docker"}, list[0].Runner.Tags)
	require.True(t, list[0].IsShared)
	require.NotEmpty(t, list[0].AssignedAt)
	require.Equal(t, http.StatusNotFound, e.do(t, stranger, http.MethodGet, base, "").Code)

	require.Equal(t, http.StatusConflict, e.do(t, u, http.MethodPut, one, `{"is_shared":false}`).Code)
	require.Equal(t, http.StatusOK, e.do(t, u, http.MethodPut, one, `{"is_shared":true}`).Code)

	w = e.do(t, u, http.MethodDelete, one, "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var del struct {
		RunnerDeleted bool `json:"runner_deleted"`
	}
	decode(t, w, &del)
	require.False(t, del.RunnerDeleted)
	w = e.do(t, u, http.MethodDelete, "/api/v1/teams/"+itoa(a.ID)+"/runners/"+itoa(r.ID), "")
	require.Equal(t, http.StatusOK, w.Code)
	decode(t, w, &del)
	require.True(t, del.RunnerDeleted)
}
