package users

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"

	"github.com/florin-rada/grm-back/internal/apperr"
	"github.com/florin-rada/grm-back/internal/models/team"
	"github.com/florin-rada/grm-back/internal/models/user"
)

type fakeStore struct {
	byGitlab   map[int64]*user.User
	byKeycloak map[string]*user.User
	byEmail    map[string]*user.User

	emailLookups []string
	updated      []user.User
	created      []*user.User
	createErrs   []error // returned by successive CreateWithPersonalTeam calls
}

func newFake() *fakeStore {
	return &fakeStore{
		byGitlab:   map[int64]*user.User{},
		byKeycloak: map[string]*user.User{},
		byEmail:    map[string]*user.User{},
	}
}

func (f *fakeStore) FindByID(ctx context.Context, id uint64) (*user.User, error) {
	return nil, apperr.ErrNotFound
}

func (f *fakeStore) FindByKeycloakSub(ctx context.Context, sub string) (*user.User, error) {
	if u, ok := f.byKeycloak[sub]; ok {
		c := *u
		return &c, nil
	}
	return nil, apperr.ErrNotFound
}

func (f *fakeStore) FindByGitlabID(ctx context.Context, id int64) (*user.User, error) {
	if u, ok := f.byGitlab[id]; ok {
		c := *u
		return &c, nil
	}
	return nil, apperr.ErrNotFound
}

func (f *fakeStore) FindByEmail(ctx context.Context, email string) (*user.User, error) {
	f.emailLookups = append(f.emailLookups, email)
	if u, ok := f.byEmail[email]; ok {
		c := *u
		return &c, nil
	}
	return nil, apperr.ErrNotFound
}

func (f *fakeStore) UpdateIdentity(ctx context.Context, u *user.User) error {
	f.updated = append(f.updated, *u)
	return nil
}

func (f *fakeStore) CreateWithPersonalTeam(ctx context.Context, u *user.User) (team.Team, error) {
	i := len(f.created)
	f.created = append(f.created, u)
	if i < len(f.createErrs) && f.createErrs[i] != nil {
		return team.Team{}, f.createErrs[i]
	}
	u.ID = 99
	return team.Team{ID: 1, OwnerID: u.ID, IsPersonal: true}, nil
}

func ptr[T any](v T) *T { return &v }

func gitlabIdentity() ExternalIdentity {
	return ExternalIdentity{
		Provider: "gitlab", GitlabUserID: 42, Email: "a@x.com", EmailVerified: true,
		Username: "alice", FullName: "Alice A",
	}
}

func TestResolveLogin_ExistingByProviderID_UpdatesProfile(t *testing.T) {
	f := newFake()
	f.byGitlab[42] = &user.User{ID: 1, Email: "a@x.com", Username: "old", GitlabUserID: ptr(int64(42))}
	got, err := NewService(f).ResolveLogin(context.Background(), gitlabIdentity())
	require.NoError(t, err)
	require.Equal(t, uint64(1), got.ID)
	require.Equal(t, "alice", got.Username)
	require.Len(t, f.updated, 1)
	require.Equal(t, "alice", f.updated[0].Username)
	require.Empty(t, f.created)
}

func TestResolveLogin_LinksByVerifiedEmail(t *testing.T) {
	f := newFake()
	f.byEmail["a@x.com"] = &user.User{ID: 7, Email: "a@x.com", Username: "alice"}
	got, err := NewService(f).ResolveLogin(context.Background(), gitlabIdentity())
	require.NoError(t, err)
	require.Equal(t, uint64(7), got.ID)
	require.NotNil(t, got.GitlabUserID)
	require.Equal(t, int64(42), *got.GitlabUserID)
	require.Len(t, f.updated, 1)
	require.Empty(t, f.created)
}

func TestResolveLogin_UnverifiedEmailConflict(t *testing.T) {
	f := newFake()
	f.byEmail["a@x.com"] = &user.User{ID: 7, Email: "a@x.com"}
	id := gitlabIdentity()
	id.EmailVerified = false
	_, err := NewService(f).ResolveLogin(context.Background(), id)
	require.ErrorIs(t, err, apperr.ErrConflict)
	require.Empty(t, f.updated)
	require.Empty(t, f.created)
}

func TestResolveLogin_CreatesUserAndPersonalTeam(t *testing.T) {
	f := newFake()
	got, err := NewService(f).ResolveLogin(context.Background(), gitlabIdentity())
	require.NoError(t, err)
	require.Len(t, f.created, 1)
	require.Equal(t, uint64(99), got.ID)
	require.Equal(t, "a@x.com", got.Email)
	require.Equal(t, "alice", got.Username)
	require.Equal(t, int64(42), *got.GitlabUserID)
	require.Nil(t, got.KeycloakSub)
}

func TestResolveLogin_DuplicateKeyRetry(t *testing.T) {
	f := newFake()
	f.createErrs = []error{&mysql.MySQLError{Number: 1062, Message: "dup"}}
	// The concurrent request inserts the row between our first lookup and the create.
	svc := NewService(&racingStore{fakeStore: f, appear: &user.User{ID: 5, Email: "a@x.com"}})
	got, err := svc.ResolveLogin(context.Background(), gitlabIdentity())
	require.NoError(t, err)
	require.Equal(t, uint64(5), got.ID)
	require.Len(t, f.created, 1)
}

// racingStore makes a user visible by email only after the first create attempt.
type racingStore struct {
	*fakeStore
	appear *user.User
}

func (r *racingStore) CreateWithPersonalTeam(ctx context.Context, u *user.User) (team.Team, error) {
	t, err := r.fakeStore.CreateWithPersonalTeam(ctx, u)
	r.byEmail[r.appear.Email] = r.appear
	return t, err
}

func TestResolveLogin_DuplicateKeyRetryUnverifiedConflicts(t *testing.T) {
	f := newFake()
	f.createErrs = []error{&mysql.MySQLError{Number: 1062}}
	svc := NewService(&racingStore{fakeStore: f, appear: &user.User{ID: 5, Email: "a@x.com"}})
	id := gitlabIdentity()
	id.EmailVerified = false
	_, err := svc.ResolveLogin(context.Background(), id)
	require.ErrorIs(t, err, apperr.ErrConflict)
}

func TestResolveLogin_DuplicateKeyNotFoundReturnsOriginal(t *testing.T) {
	f := newFake()
	orig := &mysql.MySQLError{Number: 1062}
	f.createErrs = []error{orig}
	_, err := NewService(f).ResolveLogin(context.Background(), gitlabIdentity())
	require.True(t, errors.Is(err, orig) || err == error(orig))
	require.Len(t, f.created, 1)
}

func TestResolveLogin_NormalizesEmail(t *testing.T) {
	f := newFake()
	id := gitlabIdentity()
	id.Email = " Foo@X.com "
	_, err := NewService(f).ResolveLogin(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, []string{"foo@x.com"}, f.emailLookups)
	require.Equal(t, "foo@x.com", f.created[0].Email)
}

func TestResolveLogin_UsernameFallsBackToEmailLocalPart(t *testing.T) {
	f := newFake()
	id := gitlabIdentity()
	id.Username = ""
	got, err := NewService(f).ResolveLogin(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, "a", got.Username)
}

func TestResolveLogin_Keycloak(t *testing.T) {
	f := newFake()
	got, err := NewService(f).ResolveLogin(context.Background(), ExternalIdentity{
		Provider: "keycloak", KeycloakSub: "sub-1", Email: "k@x.com", EmailVerified: true, Username: "kay",
	})
	require.NoError(t, err)
	require.Equal(t, "sub-1", *got.KeycloakSub)
	require.Nil(t, got.GitlabUserID)
}

func TestResolveLogin_EmptyEmailIsValidationError(t *testing.T) {
	_, err := NewService(newFake()).ResolveLogin(context.Background(), ExternalIdentity{Provider: "gitlab", GitlabUserID: 1})
	require.ErrorIs(t, err, apperr.ErrValidation)
}

// A verified email must not re-link an account that already belongs to a
// different identity of the same provider (would hijack the link).
func TestResolveLogin_EmailLinkedToOtherProviderIdentity_Conflict(t *testing.T) {
	cases := map[string]struct {
		existing *user.User
		id       ExternalIdentity
	}{
		"gitlab": {
			existing: &user.User{ID: 7, Email: "a@x.com", GitlabUserID: ptr(int64(99))},
			id:       gitlabIdentity(),
		},
		"keycloak": {
			existing: &user.User{ID: 7, Email: "a@x.com", KeycloakSub: ptr("other-sub")},
			id: ExternalIdentity{Provider: "keycloak", KeycloakSub: "sub-1", Email: "a@x.com",
				EmailVerified: true, Username: "alice"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFake()
			f.byEmail["a@x.com"] = tc.existing
			_, err := NewService(f).ResolveLogin(context.Background(), tc.id)
			require.ErrorIs(t, err, apperr.ErrConflict)
			require.Empty(t, f.updated)
			require.Empty(t, f.created)
		})
	}
}

func TestPersonalTeamName_FitsColumn(t *testing.T) {
	long := strings.Repeat("é", 300)
	name := personalTeamName(long)
	require.LessOrEqual(t, utf8.RuneCountInString(name), 100)
	require.True(t, strings.HasSuffix(name, " (personal)"))
	require.True(t, utf8.ValidString(name))
	require.Equal(t, "bob (personal)", personalTeamName("bob"))
}
