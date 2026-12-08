package authservice

import (
	"github.com/florin-rada/grm-back/internal/config"
	"gorm.io/gorm"
)

type AuthRepository struct {
	config *config.GitLab
	db     *gorm.DB
}

func NewAuthRepository(db *gorm.DB, config *config.GitLab) *AuthRepository {
	return &AuthRepository{db: db, config: config}
}
