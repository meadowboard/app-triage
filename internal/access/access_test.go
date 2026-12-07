package access

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

type fakeAPI struct {
	roles      map[uuid.UUID]gen.MemberRole
	projects   map[uuid.UUID]gen.ProjectVisibility
	rolesCalls int
}

func (f *fakeAPI) Roles(context.Context) (map[uuid.UUID]gen.MemberRole, error) {
	f.rolesCalls++
	return f.roles, nil
}

func (f *fakeAPI) Project(_ context.Context, id uuid.UUID) (*gen.ProjectDetail, error) {
	v, ok := f.projects[id]
	if !ok {
		return nil, errors.New("project.not_found")
	}
	return &gen.ProjectDetail{Project: gen.Project{Id: id, Visibility: v}}, nil
}

func TestCanSeeProject(t *testing.T) {
	var (
		owner, admin, member, guest, stranger = uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
		public, workspace, private            = uuid.New(), uuid.New(), uuid.New()
	)
	api := &fakeAPI{
		roles: map[uuid.UUID]gen.MemberRole{
			owner: gen.MemberRoleOwner, admin: gen.MemberRoleAdmin, member: gen.MemberRoleMember, guest: gen.MemberRoleGuest,
		},
		projects: map[uuid.UUID]gen.ProjectVisibility{
			public: gen.ProjectVisibilityPublic, workspace: gen.ProjectVisibilityWorkspace, private: gen.ProjectVisibilityPrivate,
		},
	}
	c := &Checker{API: api, Now: time.Now}
	for _, tc := range []struct {
		name            string
		person, project uuid.UUID
		want            bool
	}{
		{"anyone sees a public project", stranger, public, true},
		{"guest, public", guest, public, true},
		{"owner, private", owner, private, true},
		{"admin, private", admin, private, true},
		{"member, workspace", member, workspace, true},
		// Membership of the project or its team could grant these, but
		// the app can't check it, so it says no.
		{"member, private", member, private, false},
		{"guest, workspace", guest, workspace, false},
		{"guest, private", guest, private, false},
		{"not a member, workspace", stranger, workspace, false},
	} {
		got, err := c.CanSeeProject(context.Background(), tc.person, tc.project)
		if err != nil || got != tc.want {
			t.Errorf("%s: %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	if _, err := c.CanSeeProject(context.Background(), owner, uuid.New()); err == nil {
		t.Error("a project the app can't see: no error")
	}
}

func TestCanSeeProject_CachesRoles(t *testing.T) {
	member, workspace := uuid.New(), uuid.New()
	api := &fakeAPI{
		roles:    map[uuid.UUID]gen.MemberRole{member: gen.MemberRoleMember},
		projects: map[uuid.UUID]gen.ProjectVisibility{workspace: gen.ProjectVisibilityWorkspace},
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	c := &Checker{API: api, Now: func() time.Time { return now }}
	for range 3 {
		if _, err := c.CanSeeProject(context.Background(), member, workspace); err != nil {
			t.Fatal(err)
		}
	}
	if api.rolesCalls != 1 {
		t.Errorf("listed members %d times, want once", api.rolesCalls)
	}
	// A demoted member loses access once the cache expires.
	api.roles[member] = gen.MemberRoleGuest
	now = now.Add(time.Minute)
	if ok, _ := c.CanSeeProject(context.Background(), member, workspace); ok {
		t.Error("still allowed after the role changed and the cache expired")
	}
}
