package syncer

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/florin-rada/grm-back/internal/apperr"
)

func TestFailureReason(t *testing.T) {
	rejected := apperr.Wrap(apperr.ErrUpstream, "gitlab token refresh failed",
		&oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusBadRequest}, ErrorCode: "invalid_grant"})
	unavailable := apperr.Wrap(apperr.ErrUpstream, "gitlab token refresh failed",
		&oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusServiceUnavailable}})

	cases := map[string]struct {
		err  error
		want string
	}{
		"no credentials":   {apperr.ErrNoGitlabCredentials, ReasonNoCredentials},
		"instance":         {errInstanceMismatch, ReasonInstanceMismatch},
		"not found":        {errRunnerNotFound, ReasonRunnerNotFound},
		"refresh rejected": {rejected, ReasonUnauthorized},
		"refresh 503":      {unavailable, ReasonGitlabError},
		"other":            {errors.New("boom"), ReasonGitlabError},
	}
	for name, c := range cases {
		require.Equal(t, c.want, failureReason(c.err), name)
	}
}
