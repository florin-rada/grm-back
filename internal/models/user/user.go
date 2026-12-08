// Package user holds the user model.
package user

import "time"

// User is a row of the users table.
type User struct {
	ID           uint64 `gorm:"primaryKey"`
	Email        string
	Username     string
	FullName     string
	IsAdmin      bool
	KeycloakSub  *string
	GitlabUserID *int64
	CreatedAt    time.Time `gorm:"precision:3"`
	UpdatedAt    time.Time `gorm:"precision:3"`
}

func (User) TableName() string { return "users" }
