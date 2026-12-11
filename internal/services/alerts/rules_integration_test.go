//go:build integration && testauth

package alerts_test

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
	"github.com/florin-rada/grm-back/internal/controllers/alerts"
	"github.com/florin-rada/grm-back/internal/controllers/auth"
	"github.com/florin-rada/grm-back/internal/httpapi"
	"github.com/florin-rada/grm-back/internal/models/alert"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
	"github.com/florin-rada/grm-back/internal/services/access"
	svc "github.com/florin-rada/grm-back/internal/services/alerts"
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
	usersSvc := users.NewService(users.NewRepository(db.Public))
	mw := auth.NewMiddleware(usersSvc, nil, config.Session{RevalidateInterval: time.Minute}, nil)
	acc := access.NewService(access.NewRepository(db.Public))
	store := cookie.NewStore([]byte("test-secret-test-secret-test-secret"))
	store.Options(sessions.Options{Path: "/", MaxAge: int(time.Hour.Seconds()), HttpOnly: true})
	h := httpapi.NewRouter(httpapi.Deps{
		Config: &config.Config{}, Sessions: store, Auth: mw.RequireAuth(),
		Registrars: []httpapi.RouteRegistrar{
			auth.NewGitLabController(config.GitLab{}, nil, nil, nil, nil), alerts.New(svc.NewRulesService(svc.NewRulesRepository(db.Public), acc)),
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

const path = "/api/v1/alert_rules"

func TestRules_CRUD_Own(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, u)

	w := e.do(t, u, http.MethodPost, path, `{"type":"cost_spike","threshold":25.5}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var r alert.Rule
	decode(t, w, &r)
	require.Equal(t, u.ID, r.UserID)
	require.Equal(t, alert.RuleCostSpike, r.Type)
	require.Equal(t, "25.5", r.Threshold.String())
	require.Equal(t, "email", r.Channel)
	require.True(t, r.Enabled)
	require.Nil(t, r.TeamID)

	w = e.do(t, u, http.MethodPost, path, `{"type":"runner_health","enabled":false}`)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	var r2 alert.Rule
	decode(t, w, &r2)
	require.False(t, r2.Enabled)
	require.Nil(t, r2.Threshold)

	// Another user's rule is not listed.
	other := testutil.User(t, e.db)
	require.Equal(t, http.StatusCreated, e.do(t, other, http.MethodPost, path, `{"type":"cost_spike"}`).Code)

	var list []alert.Rule
	meta := decode(t, e.do(t, u, http.MethodGet, path, ""), &list)
	require.EqualValues(t, 2, meta.Total)
	require.Len(t, list, 2)
	require.Equal(t, r.ID, list[0].ID)
	require.Equal(t, r2.ID, list[1].ID)

	// Set team and change threshold; enabled is required.
	url := path + "/" + itoa(r.ID)
	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, u, http.MethodPut, url, `{"threshold":"10"}`).Code)
	w = e.do(t, u, http.MethodPut, url, `{"team_id":`+itoa(tm.ID)+`,"threshold":"10","enabled":false}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var up alert.Rule
	decode(t, w, &up)
	require.Equal(t, tm.ID, *up.TeamID)
	require.Equal(t, "10", up.Threshold.String())
	require.False(t, up.Enabled)

	// Absent keys leave team and threshold unchanged.
	w = e.do(t, u, http.MethodPut, url, `{"enabled":true}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	decode(t, w, &up)
	require.Equal(t, tm.ID, *up.TeamID)
	require.Equal(t, "10", up.Threshold.String())
	require.True(t, up.Enabled)

	// Explicit null clears them.
	w = e.do(t, u, http.MethodPut, url, `{"team_id":null,"threshold":null,"enabled":true}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	up = alert.Rule{}
	decode(t, w, &up)
	require.Nil(t, up.TeamID)
	require.Nil(t, up.Threshold)

	// The type is immutable.
	require.Equal(t, http.StatusUnprocessableEntity,
		e.do(t, u, http.MethodPut, url, `{"type":"runner_health","enabled":true}`).Code)

	require.Equal(t, http.StatusNoContent, e.do(t, u, http.MethodDelete, url, "").Code)
	require.Equal(t, http.StatusNotFound, e.do(t, u, http.MethodDelete, url, "").Code)
	decode(t, e.do(t, u, http.MethodGet, path, ""), &list)
	require.Len(t, list, 1)
}

func TestRules_OtherUsersRule404(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	other := testutil.User(t, e.db)
	var r alert.Rule
	decode(t, e.do(t, owner, http.MethodPost, path, `{"type":"cost_spike"}`), &r)
	url := path + "/" + itoa(r.ID)

	require.Equal(t, http.StatusNotFound, e.do(t, other, http.MethodPut, url, `{"enabled":false}`).Code)
	require.Equal(t, http.StatusNotFound, e.do(t, other, http.MethodDelete, url, "").Code)
	// Same answer as a missing id.
	missing := e.do(t, other, http.MethodDelete, path+"/999999", "")
	foreign := e.do(t, other, http.MethodDelete, url, "")
	require.Equal(t, missing.Code, foreign.Code)
	require.Equal(t, missing.Body.String(), foreign.Body.String())

	var got alert.Rule
	var list []alert.Rule
	decode(t, e.do(t, owner, http.MethodGet, path, ""), &list)
	require.Len(t, list, 1)
	got = list[0]
	require.True(t, got.Enabled)
}

func TestRules_TeamNotMember404(t *testing.T) {
	e := newEnv(t)
	owner := testutil.User(t, e.db)
	member := testutil.User(t, e.db)
	outsider := testutil.User(t, e.db)
	tm := testutil.Team(t, e.db, owner)
	testutil.Member(t, e.db, tm, member, team.RoleMember)
	body := `{"type":"cost_spike","team_id":` + itoa(tm.ID) + `}`

	require.Equal(t, http.StatusNotFound, e.do(t, outsider, http.MethodPost, path, body).Code)
	require.Equal(t, http.StatusCreated, e.do(t, member, http.MethodPost, path, body).Code)

	var r alert.Rule
	decode(t, e.do(t, outsider, http.MethodPost, path, `{"type":"cost_spike"}`), &r)
	url := path + "/" + itoa(r.ID)
	require.Equal(t, http.StatusNotFound,
		e.do(t, outsider, http.MethodPut, url, `{"team_id":`+itoa(tm.ID)+`,"enabled":true}`).Code)
}

func TestRules_NegativeThreshold422(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	require.Equal(t, http.StatusUnprocessableEntity,
		e.do(t, u, http.MethodPost, path, `{"type":"cost_spike","threshold":-1}`).Code)
	require.Equal(t, http.StatusUnprocessableEntity,
		e.do(t, u, http.MethodPost, path, `{"type":"cost_spike","threshold":"0.1234567"}`).Code)

	var r alert.Rule
	decode(t, e.do(t, u, http.MethodPost, path, `{"type":"cost_spike","threshold":0}`), &r)
	require.Equal(t, "0", r.Threshold.String())
	require.Equal(t, http.StatusUnprocessableEntity,
		e.do(t, u, http.MethodPut, path+"/"+itoa(r.ID), `{"threshold":"-0.5","enabled":true}`).Code)
}

func TestRules_UnknownType422(t *testing.T) {
	e := newEnv(t)
	u := testutil.User(t, e.db)
	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, u, http.MethodPost, path, `{"type":"bogus"}`).Code)
	require.Equal(t, http.StatusUnprocessableEntity, e.do(t, u, http.MethodPost, path, `{}`).Code)
}
