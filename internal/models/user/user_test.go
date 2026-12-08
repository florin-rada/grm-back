package user

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUser_JSONShape(t *testing.T) {
	sub := "kc-sub"
	gid := int64(42)
	b, err := json.Marshal(User{ID: 1, Email: "a@x.com", FullName: "A", KeycloakSub: &sub, GitlabUserID: &gid})
	require.NoError(t, err)
	s := string(b)
	for _, k := range []string{`"id":1`, `"email":"a@x.com"`, `"full_name":"A"`, `"is_admin":false`, `"gitlab_user_id":42`, `"created_at"`} {
		require.Contains(t, s, k)
	}
	require.NotContains(t, s, "kc-sub")
	require.NotContains(t, s, "KeycloakSub")
}
