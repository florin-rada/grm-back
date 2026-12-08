// Package user holds the user model.
package user

import "time"

// User is a row of the users table.
type User struct {
	ID           uint64    `gorm:"primaryKey" json:"id"`
	Email        string    `json:"email"`
	Username     string    `json:"username"`
	FullName     string    `json:"full_name"`
	IsAdmin      bool      `json:"is_admin"`
	KeycloakSub  *string   `json:"-"` // internal link id, not part of the API
	GitlabUserID *int64    `json:"gitlab_user_id,omitempty"`
	CreatedAt    time.Time `gorm:"precision:3" json:"created_at"`
	UpdatedAt    time.Time `gorm:"precision:3" json:"updated_at"`
}

func (User) TableName() string { return "users" }
