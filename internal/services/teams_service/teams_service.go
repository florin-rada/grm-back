package teamsservice

import (
	teamsModel "github.com/florin-rada/grm-back/internal/models/team"
	"gorm.io/gorm"
)

type TeamsService struct {
	repo TeamsRepositoryInterface
}

func NewTeamsService(db *gorm.DB, repo TeamsRepositoryInterface) *TeamsService {
	return &TeamsService{
		repo: repo,
	}
}

type TeamsRepositoryInterface interface {
	InsertTeam(team *teamsModel.Team) error
	AddUserToTeam(teamID uint, userID uint) error
	RemoveUserFromTeam(teamID uint, userID uint) error
	GetTeamByID(teamID uint) (*teamsModel.Team, error)
	GetAllTeams() ([]teamsModel.Team, error)
}

func (ts *TeamsService) AddTeam(teamName string) (*teamsModel.Team, error) {

	return nil, nil
}
