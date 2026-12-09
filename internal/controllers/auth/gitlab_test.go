package auth

import (
	"testing"

	"github.com/florin-rada/grm-back/internal/config"
)

func TestNewGitLabController_NormalizesInstanceURL(t *testing.T) {
	for _, raw := range []string{
		"https://GitLab.Example.com/api/v4",
		"https://gitlab.example.com/",
		"https://gitlab.example.com/api/v4/",
		"https://gitlab.example.com",
	} {
		g := NewGitLabController(config.GitLab{APIURL: raw}, nil, nil, nil, nil)
		if got := g.cfg.APIURL; got != "https://gitlab.example.com/api/v4" {
			t.Errorf("%q -> %q", raw, got)
		}
	}
}
