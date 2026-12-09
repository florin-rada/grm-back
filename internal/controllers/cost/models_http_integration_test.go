//go:build integration && testauth

package cost_test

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
	costctl "github.com/florin-rada/grm-back/internal/controllers/cost"
	"github.com/florin-rada/grm-back/internal/crypto"
	"github.com/florin-rada/grm-back/internal/gitlabx"
	"github.com/florin-rada/grm-back/internal/gitlabx/gitlabtest"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/costmodel"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	costsvc "github.com/florin-rada/grm-back/internal/services/cost"
	"github.com/florin-rada/grm-back/internal/services/credentials"
	reportssvc "github.com/florin-rada/grm-back/internal/services/reports"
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
	fake := gitlabtest.New(t)
	cfg := config.GitLab{
		APIURL: fake.URL(), ClientID: "id", ClientSecret: "secret",
		AuthURL: fake.RootURL() + "/oauth/authorize", TokenURL: fake.TokenURL(),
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
			costctl.NewModels(costsvc.NewModelsService(costsvc.NewModelsRepository(db.Public), acc)),
			costctl.NewReports(costsvc.NewCalculator(reportssvc.NewScoper(acc, reportssvc.NewRepository(db.Public)),
				reportssvc.NewRepository(db.Public), costsvc.NewModelsRepository(db.Public), testutil.CostConfig(t))),
		},
	})
	return &env{h: h, db: db.Public}
}

func (e *env) admin(t *testing.T) user.User {
	t.Helper()
	return testutil.User(t, e.db, func(u *user.User) { u.IsAdmin = true })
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

func decode(t *testing.T, w *httptest.ResponseRecorder, v any) httpapi.Meta {
	t.Helper()
	var out struct {
		Data json.RawMessage `json:"data"`
		Meta httpapi.Meta    `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), w.Body.String())
	if v != nil {
		require.NoError(t, json.Unmarshal(out.Data, v), w.Body.String())
	}
	return out.Meta
}

func itoa(n uint64) string { return strconv.FormatUint(n, 10) }

const path = "/api/v1/cost_models"

func TestCreateGlobal_NonAdmin403(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	w := e.do(t, u, http.MethodPost, path, `{"type":"global","rate":"0.5","currency":"USD"}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}

func TestCreateGlobal_Admin201(t *testing.T) {
	e := newEnv(t)
	a := e.admin(t)
	w := e.do(t, a, http.MethodPost, path, `{"type":"global","rate":0.5,"currency":"USD"}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var m costmodel.CostModel
	decode(t, w, &m)
	require.Equal(t, costmodel.TypeGlobal, m.Type)
	require.Equal(t, "0.5", m.Rate.String())
	require.Equal(t, a.ID, m.CreatedBy)
	// Lower-case currency is a validation error.
	w = e.do(t, a, http.MethodPost, path, `{"type":"global","rate":"1","currency":"usd"}`)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
}

func TestCreatePerTeam_Member403_Admin201(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	member := testutil.User(t, e.db)
	outsider := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	testutil.Member(t, e.db, tm, member, team.RoleMember)
	body := `{"type":"per_team","team_id":` + itoa(tm.ID) + `,"rate":"2","currency":"EUR"}`

	require.Equal(t, http.StatusForbidden, e.do(t, member, http.MethodPost, path, body).Code)
	require.Equal(t, http.StatusNotFound, e.do(t, outsider, http.MethodPost, path, body).Code)
	w := e.do(t, owner, http.MethodPost, path, body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
}

func TestCreatePerRunner_RunnerNotInTeam422(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	other := testutil.Team(t, e.db, owner)
	r := testutil.Runner(t, e.db, owner)
	testutil.Assign(t, e.db, other, r, false)
	body := `{"type":"per_runner","team_id":` + itoa(tm.ID) + `,"runner_id":` + itoa(r.ID) + `,"rate":"1","currency":"USD"}`
	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, owner, http.MethodPost, path, body).Code)

	testutil.Assign(t, e.db, tm, r, false)
	w := e.do(t, owner, http.MethodPost, path, body)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
}

func TestCreateDuplicate409(t *testing.T) {
	e := newEnv(t)
	a := e.admin(t)
	g := `{"type":"global","rate":"1","currency":"USD"}`
	require.Equal(t, http.StatusCreated, e.do(t, a, http.MethodPost, path, g).Code)
	w := e.do(t, a, http.MethodPost, path, g)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "only one global cost model can exist")

	owner := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	body := `{"type":"per_tag","team_id":` + itoa(tm.ID) + `,"tag":"docker","rate":"1","currency":"USD"}`
	require.Equal(t, http.StatusCreated, e.do(t, owner, http.MethodPost, path, body).Code)
	w = e.do(t, owner, http.MethodPost, path, body)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "a cost model already exists for this scope")
}

func TestList_OwnTeamsAndGlobalOnly(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	other := testutil.User(t, e.db)
	mine := testutil.Team(t, e.db, u)
	foreign := testutil.Team(t, e.db, other)
	g := testutil.CostModel(t, e.db)
	own := testutil.CostModel(t, e.db, func(m *costmodel.CostModel) {
		m.Type, m.TeamID = costmodel.TypePerTeam, &mine.ID
	})
	testutil.CostModel(t, e.db, func(m *costmodel.CostModel) {
		m.Type, m.TeamID = costmodel.TypePerTeam, &foreign.ID
	})

	var list []costmodel.CostModel
	meta := decode(t, e.do(t, u, http.MethodGet, path, ""), &list)
	require.EqualValues(t, 2, meta.Total)
	require.Len(t, list, 2)
	require.Equal(t, g.ID, list[0].ID)
	require.Equal(t, own.ID, list[1].ID)

	decode(t, e.do(t, u, http.MethodGet, path+"?type=global", ""), &list)
	require.Len(t, list, 1)
	decode(t, e.do(t, u, http.MethodGet, path+"?team_id="+itoa(mine.ID), ""), &list)
	require.Len(t, list, 1)
	require.Equal(t, own.ID, list[0].ID)
	require.Equal(t, http.StatusNotFound, e.do(t, u, http.MethodGet, path+"?team_id="+itoa(foreign.ID), "").Code)

	// A user without teams still sees the global model.
	loner := testutil.User(t, e.db)
	decode(t, e.do(t, loner, http.MethodGet, path, ""), &list)
	require.Len(t, list, 1)
}

func TestUpdate_ShapeImmutable(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	m := testutil.CostModel(t, e.db, func(m *costmodel.CostModel) {
		m.Type, m.TeamID, m.CreatedBy = costmodel.TypePerTeam, &tm.ID, owner.ID
	})
	url := path + "/" + itoa(m.ID)

	w := e.do(t, owner, http.MethodPut, url, `{"type":"global","rate":"3","currency":"USD"}`)
	require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "the scope of a cost model cannot change")

	w = e.do(t, owner, http.MethodPut, url, `{"rate":"3.25","currency":"EUR"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var got costmodel.CostModel
	decode(t, w, &got)
	require.Equal(t, "3.25", got.Rate.String())
	require.Equal(t, "EUR", got.Currency)
	require.Equal(t, costmodel.TypePerTeam, got.Type)
	require.Equal(t, &tm.ID, got.TeamID)
}

func TestDelete_Foreign404(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	stranger := testutil.User(t, e.db)
	m := testutil.CostModel(t, e.db, func(m *costmodel.CostModel) {
		m.Type, m.TeamID, m.CreatedBy = costmodel.TypePerTeam, &tm.ID, owner.ID
	})
	url := path + "/" + itoa(m.ID)
	missing := path + "/" + itoa(m.ID+1000000)
	foreign := e.do(t, stranger, http.MethodDelete, url, "")
	require.Equal(t, http.StatusNotFound, foreign.Code)
	absent := e.do(t, stranger, http.MethodDelete, missing, "")
	require.Equal(t, absent.Body.String(), foreign.Body.String(), "a foreign model must look missing")
	put := e.do(t, stranger, http.MethodPut, url, `{"rate":"1","currency":"USD"}`)
	require.Equal(t, http.StatusNotFound, put.Code)
	require.Equal(t, absent.Body.String(), put.Body.String())
	require.Equal(t, http.StatusNoContent, e.do(t, owner, http.MethodDelete, url, "").Code)
	require.Equal(t, http.StatusNotFound, e.do(t, owner, http.MethodDelete, url, "").Code)
}

func TestTopLists_LimitBounds(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	for _, p := range []string{"top_jobs", "top_runners"} {
		base := "/api/v1/reports/cost/" + p
		for _, q := range []string{"?limit=0", "?limit=101", "?limit=abc"} {
			w := e.do(t, u, http.MethodGet, base+q, "")
			require.Equal(t, http.StatusUnprocessableEntity, w.Code, p+q+w.Body.String())
		}
		for _, q := range []string{"", "?limit=1", "?limit=100"} {
			w := e.do(t, u, http.MethodGet, base+q, "")
			require.Equal(t, http.StatusOK, w.Code, p+q+w.Body.String())
			var out map[string]json.RawMessage
			decode(t, w, &out)
			require.NotNil(t, out)
			require.Empty(t, out)
		}
	}
}

func TestAnomalies_EmptyScopeIsEmptyArray(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	w := e.do(t, u, http.MethodGet, "/api/v1/reports/cost/anomalies", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var out struct {
		Data json.RawMessage `json:"data"`
	}
	decode(t, w, &out)
	if len(out.Data) == 0 { // the envelope may be the bare array
		require.JSONEq(t, "[]", w.Body.String())
		return
	}
	require.JSONEq(t, "[]", string(out.Data))
}
