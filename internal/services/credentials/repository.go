// Package credentials stores GitLab credentials encrypted at rest in the
// private database (see docs/adr/0006-gitlab-api-credentials.md).
package credentials

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/oauth2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/crypto"
)

// Credentials is a user's decrypted GitLab credentials.
type Credentials struct {
	UserID              uint64
	InstanceURL         string
	OAuthAccessToken    string
	OAuthRefreshToken   string
	OAuthExpiresAt      *time.Time
	PAT, PATInstanceURL string
	UpdatedAt           time.Time
}

// row is the stored form. UpdatedAt is read-only for gorm: the database (or the
// explicit CAS update) owns it.
type row struct {
	UserID               uint64     `gorm:"column:user_id;primaryKey"`
	InstanceURL          string     `gorm:"column:instance_url"`
	OAuthAccessTokenEnc  []byte     `gorm:"column:oauth_access_token_enc"`
	OAuthRefreshTokenEnc []byte     `gorm:"column:oauth_refresh_token_enc"`
	OAuthExpiresAt       *time.Time `gorm:"column:oauth_expires_at"`
	PATEnc               []byte     `gorm:"column:pat_enc"`
	PATInstanceURL       *string    `gorm:"column:pat_instance_url"`
	UpdatedAt            time.Time  `gorm:"column:updated_at;->"`
}

func (row) TableName() string { return "gitlab_credentials" }

const table = "gitlab_credentials"

// Repository persists credentials.
type Repository struct {
	db     *gorm.DB
	sealer *crypto.Sealer
}

// NewRepository returns a Repository over the private database.
func NewRepository(privateDB *gorm.DB, s *crypto.Sealer) *Repository {
	return &Repository{db: privateDB, sealer: s}
}

func (r *Repository) seal(plain string) ([]byte, error) {
	b, err := r.sealer.Seal([]byte(plain))
	if err != nil {
		return nil, fmt.Errorf("seal credential: %w", err)
	}
	return b, nil
}

func (r *Repository) open(enc []byte) (string, error) {
	if len(enc) == 0 {
		return "", nil
	}
	b, err := r.sealer.Open(enc)
	if err != nil {
		return "", fmt.Errorf("open credential: %w", err)
	}
	return string(b), nil
}

func msTime(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

// Get returns the decrypted credentials, or apperr.ErrNotFound.
func (r *Repository) Get(ctx context.Context, userID uint64) (*Credentials, error) {
	var rw row
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Take(&rw).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperr.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get gitlab credentials: %w", err)
	}
	c := &Credentials{
		UserID:         rw.UserID,
		InstanceURL:    rw.InstanceURL,
		OAuthExpiresAt: rw.OAuthExpiresAt,
		UpdatedAt:      rw.UpdatedAt,
	}
	if rw.PATInstanceURL != nil {
		c.PATInstanceURL = *rw.PATInstanceURL
	}
	if c.OAuthAccessToken, err = r.open(rw.OAuthAccessTokenEnc); err != nil {
		return nil, err
	}
	if c.OAuthRefreshToken, err = r.open(rw.OAuthRefreshTokenEnc); err != nil {
		return nil, err
	}
	if c.PAT, err = r.open(rw.PATEnc); err != nil {
		return nil, err
	}
	return c, nil
}

// oauthColumns returns the encrypted OAuth column values for tok.
func (r *Repository) oauthColumns(tok *oauth2.Token) (map[string]any, error) {
	acc, err := r.seal(tok.AccessToken)
	if err != nil {
		return nil, err
	}
	var ref []byte
	if tok.RefreshToken != "" {
		if ref, err = r.seal(tok.RefreshToken); err != nil {
			return nil, err
		}
	}
	var exp any
	if !tok.Expiry.IsZero() {
		exp = msTime(tok.Expiry)
	}
	return map[string]any{
		"oauth_access_token_enc":  acc,
		"oauth_refresh_token_enc": ref,
		"oauth_expires_at":        exp,
	}, nil
}

// SaveOAuth upserts the OAuth tokens and the instance they belong to.
func (r *Repository) SaveOAuth(ctx context.Context, userID uint64, instanceURL string, tok *oauth2.Token) error {
	cols, err := r.oauthColumns(tok)
	if err != nil {
		return err
	}
	cols["user_id"] = userID
	cols["instance_url"] = instanceURL
	update := []string{"instance_url", "oauth_access_token_enc", "oauth_refresh_token_enc", "oauth_expires_at"}
	err = r.db.WithContext(ctx).Table(table).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns(update),
	}).Create(cols).Error
	if err != nil {
		return fmt.Errorf("save gitlab oauth: %w", err)
	}
	return nil
}

// CompareAndSwapOAuth replaces the OAuth tokens only if the row's updated_at is
// still prevUpdatedAt. The new updated_at is always strictly greater, so a
// stale writer cannot succeed after a successful swap.
func (r *Repository) CompareAndSwapOAuth(ctx context.Context, userID uint64, tok *oauth2.Token, prevUpdatedAt time.Time) (bool, error) {
	cols, err := r.oauthColumns(tok)
	if err != nil {
		return false, err
	}
	prev := msTime(prevUpdatedAt)
	next := msTime(time.Now())
	if min := prev.Add(time.Millisecond); next.Before(min) {
		next = min
	}
	cols["updated_at"] = next
	res := r.db.WithContext(ctx).Table(table).
		Where("user_id = ? AND updated_at = ?", userID, prev).
		UpdateColumns(cols)
	if res.Error != nil {
		return false, fmt.Errorf("swap gitlab oauth: %w", res.Error)
	}
	return res.RowsAffected == 1, nil
}

// SetPAT upserts the personal access token and its instance.
func (r *Repository) SetPAT(ctx context.Context, userID uint64, instanceURL, pat string) error {
	enc, err := r.seal(pat)
	if err != nil {
		return err
	}
	err = r.db.WithContext(ctx).Table(table).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"pat_enc", "pat_instance_url"}),
	}).Create(map[string]any{
		"user_id":          userID,
		"pat_enc":          enc,
		"pat_instance_url": instanceURL,
	}).Error
	if err != nil {
		return fmt.Errorf("set gitlab pat: %w", err)
	}
	return nil
}

// ClearPAT removes the personal access token, keeping any OAuth tokens.
func (r *Repository) ClearPAT(ctx context.Context, userID uint64) error {
	err := r.db.WithContext(ctx).Table(table).Where("user_id = ?", userID).
		UpdateColumns(map[string]any{"pat_enc": nil, "pat_instance_url": nil}).Error
	if err != nil {
		return fmt.Errorf("clear gitlab pat: %w", err)
	}
	return nil
}

// Delete removes all of the user's credentials.
func (r *Repository) Delete(ctx context.Context, userID uint64) error {
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&row{}).Error; err != nil {
		return fmt.Errorf("delete gitlab credentials: %w", err)
	}
	return nil
}
