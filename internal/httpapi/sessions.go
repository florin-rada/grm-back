package httpapi

import (
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	gcontext "github.com/gorilla/context"
	gsessions "github.com/gorilla/sessions"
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
//
// Session values (Keycloak access and refresh tokens among them) are signed
// and AES-256 encrypted; both keys are derived from cfg.Secret with HKDF.
func NewSessionStore(db *gorm.DB, cfg config.Session, quit <-chan struct{}) sessions.Store {
	hashKey, blockKey := sessionKeys(cfg.Secret)
	gs := gormstore.NewOptions(db, gormstore.Options{SkipCreateTable: true}, hashKey, blockKey)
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

// sessionKeys derives the 64-byte signing key and the 32-byte AES-256
// encryption key from the configured secret.
func sessionKeys(secret string) (hashKey, blockKey []byte) {
	derive := func(info string, n int) []byte {
		k, err := hkdf.Key(sha256.New, []byte(secret), nil, info, n)
		if err != nil { // only for n beyond 255*32 bytes
			panic(fmt.Sprintf("httpapi: derive session key: %v", err))
		}
		return k
	}
	return derive("grm-back session signing", 64), derive("grm-back session encryption", 32)
}

// RotateSessionID deletes the current server-side session and makes the next
// Save issue a new id, so a session id planted before login (session
// fixation) never becomes a logged-in session. Call it before writing the
// logged-in values; the caller's Save then stores them under the new id.
func RotateSessionID(c *gin.Context) error {
	gs, ok := sessions.Default(c).(interface{ Session() *gsessions.Session })
	if !ok {
		return errors.New("httpapi: session does not support id rotation")
	}
	s := gs.Session()
	if s == nil {
		return errors.New("httpapi: no session to rotate")
	}
	opts := *s.Options
	// MaxAge < 0 makes gormstore delete the stored row. Its expiring cookie
	// goes to a throwaway writer: the caller's Save sets the new cookie.
	s.Options.MaxAge = -1
	err := s.Save(c.Request, discardWriter{})
	s.Options = &opts
	if err != nil {
		return fmt.Errorf("httpapi: delete old session: %w", err)
	}
	// gormstore caches the loaded row per request in gorilla/context; forget
	// it so the next Save inserts a fresh row with a fresh random id.
	gcontext.Clear(c.Request)
	s.ID = ""
	return nil
}

// discardWriter is an http.ResponseWriter that drops everything.
type discardWriter struct{}

func (discardWriter) Header() http.Header         { return http.Header{} }
func (discardWriter) Write(b []byte) (int, error) { return len(b), nil }
func (discardWriter) WriteHeader(int)             {}
