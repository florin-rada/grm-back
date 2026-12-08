package teamsservice

import (
	teamsModel "github.com/florin-rada/grm-back/internal/models/team"
	"gorm.io/gorm"
)

type TeamsRepository struct {
	db *gorm.DB
}

func NewTeamsRepository(db *gorm.DB) *TeamsRepository {
	return &TeamsRepository{
		db: db,
	}
}

func (tr *TeamsRepository) InsertTeam(team *teamsModel.Team) error {
	resp := tr.db.Create(&team)
	return resp.Error
}

func (tr *TeamsRepository) AddUserToTeam(teamID uint, userID uint) error {
	return nil
}

func (tr *TeamsRepository) RemoveUserFromTeam(teamID uint, userID uint) error {
	resp := tr.db.Model(&teamsModel.Team{}).Where("id = ?", teamID).Association("Users").Delete(&userID)
	if resp != nil {
		return resp
	}
	return nil
}

func (tr *TeamsRepository) GetTeamByID(teamID uint) (*teamsModel.Team, error) {
	team := &teamsModel.Team{}
	resp := tr.db.Preload("Users").First(team, teamID)
	if resp.Error != nil {
		return nil, resp.Error
	}
	return team, nil
}

func (tr *TeamsRepository) GetAllTeams() ([]teamsModel.Team, error) {
	var teams []teamsModel.Team
	resp := tr.db.Preload("Users").Find(&teams)
	if resp.Error != nil {
		return nil, resp.Error
	}
	return teams, nil
}
