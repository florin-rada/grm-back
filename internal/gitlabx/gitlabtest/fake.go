// Package gitlabtest is an httptest-based fake GitLab API for tests.
package gitlabtest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v2"
)

const apiPrefix = "/api/v4"

// Fake is a fake GitLab server. Routes are served both under /api/v4 and at the
// root (OAuth endpoints live at the root on real GitLab).
type Fake struct {
	srv *httptest.Server

	mu       sync.Mutex
	user     gl.User
	access   string
	refresh  string
	expires  int
	runners  map[int64]*gl.RunnerDetails
	runOrder []int64
	runJobs  map[int64][]gl.Job
	jobs     map[[2]int64]gl.Job
	fail     map[string][]int
	requests []*http.Request
}

// New starts a fake server that is closed when the test ends.
func New(t *testing.T) *Fake {
	t.Helper()
	f := &Fake{
		runners: map[int64]*gl.RunnerDetails{},
		runJobs: map[int64][]gl.Job{},
		jobs:    map[[2]int64]gl.Job{},
		fail:    map[string][]int{},
		user:    gl.User{ID: 1, Username: "fake"},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// URL is the API base, ending in /api/v4.
func (f *Fake) URL() string { return f.srv.URL + apiPrefix }

// RootURL is the server root without /api/v4.
func (f *Fake) RootURL() string { return f.srv.URL }

// TokenURL is the OAuth token endpoint.
func (f *Fake) TokenURL() string { return f.srv.URL + "/oauth/token" }

// SetUser sets the response of GET /user.
func (f *Fake) SetUser(u gl.User) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.user = u
}

// SetToken sets what POST /oauth/token returns.
func (f *Fake) SetToken(access, refresh string, expiresIn int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.access, f.refresh, f.expires = access, refresh, expiresIn
}

// AddRunner registers or replaces a runner.
func (f *Fake) AddRunner(r gl.RunnerDetails) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.runners[r.ID]; !ok {
		f.runOrder = append(f.runOrder, r.ID)
	}
	f.runners[r.ID] = &r
}

// AddRunnerJobs appends jobs to a runner's job list.
func (f *Fake) AddRunnerJobs(runnerID int64, jobs []gl.Job) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runJobs[runnerID] = append(f.runJobs[runnerID], jobs...)
}

// SetJob sets the response of GET /projects/:pid/jobs/:id.
func (f *Fake) SetJob(projectID, jobID int64, j gl.Job) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.jobs[[2]int64{projectID, jobID}] = j
}

// FailNext makes the next request whose path (without the /api/v4 prefix)
// equals path, for example "/user", answer with status. Calls queue up.
func (f *Fake) FailNext(path string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[path] = append(f.fail[path], status)
}

// Requests returns the requests received so far, oldest first. Bodies are
// already consumed.
func (f *Fake) Requests() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.requests...)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *Fake) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, apiPrefix)

	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(r.Context()))
	if q := f.fail[path]; len(q) > 0 {
		status := q[0]
		f.fail[path] = q[1:]
		f.mu.Unlock()
		writeJSON(w, status, map[string]string{"message": http.StatusText(status)})
		return
	}
	f.mu.Unlock()

	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case r.Method == http.MethodGet && path == "/user":
		f.mu.Lock()
		u := f.user
		f.mu.Unlock()
		writeJSON(w, 200, u)
	case r.Method == http.MethodPost && path == "/oauth/token":
		f.mu.Lock()
		resp := map[string]any{
			"access_token":  f.access,
			"refresh_token": f.refresh,
			"token_type":    "Bearer",
			"expires_in":    f.expires,
		}
		f.mu.Unlock()
		writeJSON(w, 200, resp)
	case r.Method == http.MethodGet && path == "/runners":
		f.listRunners(w)
	case len(parts) == 2 && parts[0] == "runners":
		f.runner(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "runners" && parts[2] == "jobs" && r.Method == http.MethodGet:
		f.runnerJobs(w, r, parts[1])
	case len(parts) == 4 && parts[0] == "projects" && parts[2] == "jobs" && r.Method == http.MethodGet:
		f.job(w, parts[1], parts[3])
	case len(parts) == 4 && parts[0] == "projects" && parts[2] == "pipelines" && r.Method == http.MethodGet:
		pid, _ := strconv.ParseInt(parts[1], 10, 64)
		id, _ := strconv.ParseInt(parts[3], 10, 64)
		writeJSON(w, 200, map[string]any{"id": id, "project_id": pid, "status": "success"})
	case len(parts) == 2 && parts[0] == "projects" && r.Method == http.MethodGet:
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		writeJSON(w, 200, map[string]any{"id": id, "name": "project-" + parts[1], "path_with_namespace": "group/project-" + parts[1]})
	default:
		writeJSON(w, 404, map[string]string{"message": "404 Not Found"})
	}
}

func (f *Fake) listRunners(w http.ResponseWriter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]gl.RunnerDetails, 0, len(f.runOrder))
	for _, id := range f.runOrder {
		out = append(out, *f.runners[id])
	}
	writeJSON(w, 200, out)
}

func (f *Fake) runner(w http.ResponseWriter, r *http.Request, idStr string) {
	id, _ := strconv.ParseInt(idStr, 10, 64)
	f.mu.Lock()
	defer f.mu.Unlock()
	rn, ok := f.runners[id]
	if !ok {
		writeJSON(w, 404, map[string]string{"message": "404 Runner Not Found"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, rn)
	case http.MethodPut:
		upd := *rn
		if err := json.NewDecoder(r.Body).Decode(&upd); err != nil {
			writeJSON(w, 400, map[string]string{"message": "bad body"})
			return
		}
		upd.ID = id
		*rn = upd
		writeJSON(w, 200, rn)
	default:
		writeJSON(w, 405, map[string]string{"message": "method not allowed"})
	}
}

func (f *Fake) runnerJobs(w http.ResponseWriter, r *http.Request, idStr string) {
	id, _ := strconv.ParseInt(idStr, 10, 64)
	f.mu.Lock()
	jobs := append([]gl.Job(nil), f.runJobs[id]...)
	f.mu.Unlock()

	q := r.URL.Query()
	sort.SliceStable(jobs, func(i, j int) bool { return jobs[i].ID < jobs[j].ID })
	if q.Get("sort") == "desc" {
		for i, j := 0, len(jobs)-1; i < j; i, j = i+1, j-1 {
			jobs[i], jobs[j] = jobs[j], jobs[i]
		}
	}
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	per, _ := strconv.Atoi(q.Get("per_page"))
	if per < 1 {
		per = 20
	}
	start := (page - 1) * per
	if start > len(jobs) {
		start = len(jobs)
	}
	end := start + per
	next := ""
	if end < len(jobs) {
		next = strconv.Itoa(page + 1)
	} else {
		end = len(jobs)
	}
	w.Header().Set("X-Page", strconv.Itoa(page))
	w.Header().Set("X-Per-Page", strconv.Itoa(per))
	w.Header().Set("X-Total", strconv.Itoa(len(jobs)))
	w.Header().Set("X-Next-Page", next)
	writeJSON(w, 200, jobs[start:end])
}

func (f *Fake) job(w http.ResponseWriter, pidStr, idStr string) {
	pid, _ := strconv.ParseInt(pidStr, 10, 64)
	id, _ := strconv.ParseInt(idStr, 10, 64)
	f.mu.Lock()
	j, ok := f.jobs[[2]int64{pid, id}]
	f.mu.Unlock()
	if !ok {
		writeJSON(w, 404, map[string]string{"message": "404 Job Not Found"})
		return
	}
	writeJSON(w, 200, j)
}
