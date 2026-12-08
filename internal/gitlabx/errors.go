package gitlabx

import (
	"errors"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v2"
)

// IsAuthError reports whether err is a GitLab API response with status 401 or
// 403, meaning the credentials were rejected.
func IsAuthError(err error) bool {
	var er *gl.ErrorResponse
	if !errors.As(err, &er) {
		return false
	}
	code := er.StatusCode
	if code == 0 && er.Response != nil {
		code = er.Response.StatusCode
	}
	return code == http.StatusUnauthorized || code == http.StatusForbidden
}
