package httpapi

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/florin-rada/grm-back/internal/config"
	"github.com/gin-contrib/cors"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

// SessionName is the session cookie name.
const SessionName = "GILMO_SESSION"

// RouteRegistrar adds routes to the public and authenticated groups.
type RouteRegistrar interface {
	Register(public, authed *gin.RouterGroup)
}

// Deps are the router's dependencies.
type Deps struct {
	Config     *config.Config
	Sessions   sessions.Store
	Auth       gin.HandlerFunc
	Registrars []RouteRegistrar
}

// NewRouter builds the engine: recovery, request logging, CORS and sessions
// on the root, /api/v1 with a health check, and the registrars' routes.
func NewRouter(d Deps) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery(), requestLog())
	if len(d.Config.HTTP.CORSOrigins) > 0 { // cors.New panics on an empty origin list
		r.Use(cors.New(cors.Config{
			AllowOrigins:     d.Config.HTTP.CORSOrigins,
			AllowCredentials: true,
			AllowMethods:     []string{"GET", "PUT", "POST", "DELETE", "PATCH", "OPTIONS", "HEAD"},
			AllowHeaders:     []string{"Content-Type", "Content-Length", "Accept-Encoding", "Authorization", "Cache-Control", "Private-Token"},
			MaxAge:           12 * time.Hour,
		}))
	}
	r.Use(sessions.Sessions(SessionName, d.Sessions))

	public := r.Group("/api/v1")
	public.GET("/health", func(c *gin.Context) { OK(c, http.StatusOK, gin.H{"status": "ok"}) })

	auth := d.Auth
	if auth == nil {
		auth = DenyAll
	}
	authed := public.Group("")
	authed.Use(auth)

	for _, reg := range d.Registrars {
		reg.Register(public, authed)
	}

	if dir := d.Config.HTTP.StaticDir; dir != "" {
		serveSPA(r, dir)
	}
	return r
}

// serveSPA serves static files from dir and falls back to index.html for
// non-API paths.
func serveSPA(r *gin.Engine, dir string) {
	fs := http.Dir(dir)
	index := filepath.Join(dir, "index.html")
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if p == "/api" || strings.HasPrefix(p, "/api/") ||
			(c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead) {
			Fail(c, errNotFoundRoute)
			return
		}
		if hasDotDot(p) { // traversal attempt: never resolve, answer like any unknown route
			Fail(c, errNotFoundRoute)
			return
		}
		clean := path.Clean("/" + p)
		if !hasDotSegment(clean) {
			if st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(clean))); err == nil && !st.IsDir() {
				c.FileFromFS(clean, fs)
				return
			}
		}
		if _, err := os.Stat(index); err != nil {
			Fail(c, errNotFoundRoute)
			return
		}
		c.File(index)
	})
}

// hasDotDot reports whether the raw path has a ".." segment.
func hasDotDot(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

// hasDotSegment reports whether any segment of a cleaned slash path starts
// with "." (dotfiles such as .env are never served).
func hasDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}
