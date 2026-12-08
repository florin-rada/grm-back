package httpapi

import (
	"net/http"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/wader/gormstore/v2"
	"gorm.io/gorm"

	"github.com/florin-rada/grm-back/internal/config"
)

// sessionCleanupInterval is how often expired sessions are deleted.
const sessionCleanupInterval = time.Hour

// gormSessionStore adapts gormstore to gin-contrib/sessions.
type gormSessionStore struct{ *gormstore.Store }

func (s gormSessionStore) Options(o sessions.Options) { s.Store.SessionOpts = o.ToGorillaOptions() }

// NewSessionStore returns the session store backed by the private DB's
// sessions table (private migration 000002; the store never creates it).
// Expired sessions are cleaned up hourly until quit is closed.
func NewSessionStore(db *gorm.DB, cfg config.Session, quit <-chan struct{}) sessions.Store {
	gs := gormstore.NewOptions(db, gormstore.Options{SkipCreateTable: true}, []byte(cfg.Secret))
	go gs.PeriodicCleanup(sessionCleanupInterval, quit)
	st := gormSessionStore{gs}
	st.Options(sessions.Options{
		Path:     "/",
		MaxAge:   int(cfg.MaxAge.Seconds()),
		Secure:   cfg.Secure,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return st
}
