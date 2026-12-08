package gitlabx

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeInstanceURL(t *testing.T) {
	ok := map[string]string{
		"HTTPS://GitLab.com/api/v4/":   "https://gitlab.com/api/v4",
		"https://gitlab.example":       "https://gitlab.example/api/v4",
		"https://gitlab.example/sub/":  "https://gitlab.example/sub/api/v4",
		"http://localhost:8080/api/v4": "http://localhost:8080/api/v4",
		"http://127.0.0.1:9000":        "http://127.0.0.1:9000/api/v4",
	}
	for in, want := range ok {
		got, err := NormalizeInstanceURL(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"http://10.0.0.1/api/v4", "ftp://gitlab.com", "", "gitlab.com", "https://u:p@gitlab.com"} {
		_, err := NormalizeInstanceURL(in)
		assert.Error(t, err, in)
	}
}
