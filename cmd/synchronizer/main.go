package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"runtime"
	"runtime/pprof"
	"time"

	"github.com/florin-rada/grm-back/internal/database"
	"github.com/florin-rada/grm-back/internal/models/gitlab"
	"github.com/florin-rada/grm-back/internal/models/keycloak"
	"github.com/florin-rada/grm-back/internal/models/queue"
	"github.com/florin-rada/grm-back/internal/models/runners"
	"github.com/florin-rada/grm-back/internal/models/synchronized"
	users_model "github.com/florin-rada/grm-back/internal/models/user"
	jobs_service "github.com/florin-rada/grm-back/internal/services/jobs_service"
	runners_service "github.com/florin-rada/grm-back/internal/services/runners_service"

	gl "gitlab.com/gitlab-org/api/client-go/v2"
	"gorm.io/gorm"
)

type UserData struct {
	GitToken      string
	BaseGitlabURL string
	MaxRunners    int
	RunnersToSync []runners.Runner
}

var userData map[string]UserData
var updateUserDataChannel chan string
var syncTycker *time.Ticker

func loadData(rr *runners_service.RunnerRepository) error {
	users, err := keycloak.GetUsers()
	if err != nil {
		return err
	}
	for _, u := range users {
		ud, err := getUserData(rr, *u.ID)
		if err != nil {
			return err
		}
		userData[*u.ID] = ud

	}
	return nil
}

func getUserData(rr *runners_service.RunnerRepository, id string) (UserData, error) {
	ud := UserData{}
	ugd, err := users_model.GetUserGitDetails(id)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return UserData{}, err
	} else if err != nil && errors.Is(err, gorm.ErrRecordNotFound) {
		ugd = &users_model.GitlabDetails{}
	}
	uo, err := users_model.GetOfferForUser(id)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return UserData{}, err
	}
	ud.MaxRunners = uo.MaxRunners
	ud.GitToken = ugd.Token
	ud.BaseGitlabURL = ugd.InstanceURL
	if ud.GitToken != "" && ud.BaseGitlabURL != "" {
		ur, err := rr.GetRunnersToSync(id, ud.MaxRunners)
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return UserData{}, err
		}
		ud.RunnersToSync = ur
	}
	return ud, nil
}

func updateUserData(rr *runners_service.RunnerRepository) error {
	for {
		select {
		case userID := <-updateUserDataChannel:
			{
				ud, err := getUserData(rr, userID)
				if err != nil {
					return err
				}
				userData[userID] = ud
			}
		// if we timeout and receive nothing in this time, it means there's nothing to update so we exit
		// to allow other functions to do their job
		case <-time.After(1 * time.Second):
			{
				return nil
			}
		}
	}
}

func addUpdateStatusesToQueue(qm queue.QueueManager, gitClient *gl.Client, rs *runners_service.RunnersService, runnerID int64) {
	qm.AddToQueue(func(...interface{}) {
		rs.SyncRunnerStatus(gitClient, runnerID)
	})
}

func addUpdateRunnerJobsToQueue(qm queue.QueueManager, gitClient *gl.Client, userID string, js *jobs_service.JobsService, runnerID int64) {
	qm.AddToQueue(func(...interface{}) {
		js.SyncRunnerJobs(gitClient, userID, runnerID)
	})
}

var cpuprofile = flag.String("cpuprofile", "", "write cpu profile to file")

func main() {
	flag.Parse()
	if *cpuprofile != "" {
		fmt.Printf("\nCreating profile file at %s\n", *cpuprofile)
		f, err := os.Create(*cpuprofile)
		if err != nil {
			log.Fatal(err)
		}
		pprof.StartCPUProfile(f)
		defer pprof.StopCPUProfile()
	}
	qm := queue.NewQueueManager(runtime.NumCPU()*1000, runtime.NumCPU()*100)
	rr := runners_service.NewRunnerRepository(database.PublicDB)
	err := loadData(rr)
	if err != nil {
		panic(err.Error())
	}

	//counter := 0
	for {
		<-syncTycker.C

		updateUserData(rr)
		for userID, ud := range userData {
			if ud.BaseGitlabURL == "" || ud.GitToken == "" {
				continue
			}
			gitClient, err := gitlab.GetClient(ud.BaseGitlabURL, ud.GitToken)
			if err != nil {
				continue
			}
			rr := runners_service.NewRunnerRepository(database.PublicDB)
			rs := runners_service.NewRunnersService(rr)
			js := jobs_service.NewJobsService(jobs_service.NewJobsRepository(database.PublicDB), synchronized.NewSynchronizedRepository(database.PublicDB))
			for _, r := range ud.RunnersToSync {
				// first, update the runner statuses
				addUpdateStatusesToQueue(qm, gitClient, rs, r.ID)
				// second, we update the jobs
				addUpdateRunnerJobsToQueue(qm, gitClient, userID, js, r.ID)
			}
		}
	}
}

func init() {
	userData = make(map[string]UserData)
	updateUserDataChannel = make(chan string, 1000)
	syncTycker = time.NewTicker(60 * time.Second)
}
