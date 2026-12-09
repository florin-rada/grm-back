// Package gitlabx holds the GitLab client plumbing: instance URL handling, a
// client factory that refreshes OAuth tokens, and OAuth configuration
// (see docs/adr/0006-gitlab-api-credentials.md).
package gitlabx

import (
	"net"
	"net/url"
	"strings"

	"github.com/florin-rada/grm-back/internal/apperr"
)

const apiPath = "/api/v4"

// NormalizeInstanceURL returns the canonical GitLab API base URL for raw:
// lowercase scheme and host, no trailing slash, and a /api/v4 suffix. Plain
// http is accepted only for loopback hosts (local development and tests).
func NormalizeInstanceURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", apperr.Validation("instance URL must be an absolute http(s) URL")
	}
	if u.User != nil {
		return "", apperr.Validation("instance URL must not contain credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", apperr.Validation("instance URL has no host")
	}
	switch scheme {
	case "https":
	case "http":
		if !isLoopback(host) {
			return "", apperr.Validation("instance URL must use https")
		}
	default:
		return "", apperr.Validation("instance URL must use https")
	}
	hostport := host
	if strings.Contains(host, ":") {
		hostport = "[" + host + "]"
	}
	if p := u.Port(); p != "" {
		hostport += ":" + p
	}
	path := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(path, apiPath) {
		path += apiPath
	}
	return scheme + "://" + hostport + path, nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
