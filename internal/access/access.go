// Package access decides, conservatively, whether a person may see an
// item, for callers the server doesn't check for the app: agents calling
// the app's tools name any item they like.
//
// It applies only the rules it can check with the app's own scopes (the
// person's workspace role and the project's visibility,
// specs/permissions.md) and says no whenever access could come only from
// something it can't see, such as project or team membership. So it may
// refuse a person who could see an item, but never lets through one who
// couldn't.
package access

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/oapi-codegen/nullable"
)

// API is what the checker needs from the Meadowboard API.
type API interface {
	// Roles returns the workspace role of every human member.
	Roles(ctx context.Context) (map[uuid.UUID]gen.MemberRole, error)
	// Project returns a project.
	Project(ctx context.Context, id uuid.UUID) (*gen.ProjectDetail, error)
}

// Checker answers whether a person may see an item. It caches the member
// list for TTL.
type Checker struct {
	API API
	// TTL is how long the member list is reused. Defaults to one minute.
	TTL time.Duration
	Now func() time.Time

	mu      sync.Mutex
	roles   map[uuid.UUID]gen.MemberRole
	fetched time.Time
}

// CanSeeProject reports whether the person may see items of the project
// that are neither confidential nor embargoed. Callers must check those
// restrictions themselves.
func (c *Checker) CanSeeProject(ctx context.Context, person, projectID uuid.UUID) (bool, error) {
	detail, err := c.API.Project(ctx, projectID)
	if err != nil {
		return false, err
	}
	p := detail.Project
	if p.Visibility == gen.ProjectVisibilityPublic {
		return true, nil
	}
	role, err := c.role(ctx, person)
	if err != nil {
		return false, err
	}
	switch role {
	case gen.MemberRoleOwner, gen.MemberRoleAdmin:
		return true, nil
	case gen.MemberRoleMember:
		return p.Visibility == gen.ProjectVisibilityWorkspace, nil
	}
	// A guest, or not a member: only project or team membership could
	// grant access, and the app can't see it.
	return false, nil
}

func (c *Checker) role(ctx context.Context, person uuid.UUID) (gen.MemberRole, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := c.TTL
	if ttl == 0 {
		ttl = time.Minute
	}
	now := c.Now()
	if c.roles == nil || now.Sub(c.fetched) >= ttl {
		roles, err := c.API.Roles(ctx)
		if err != nil {
			return "", err
		}
		c.roles, c.fetched = roles, now
	}
	return c.roles[person], nil
}

// SDK implements API with the public API.
type SDK struct {
	Client *meadowboard.Client
}

// Roles implements API.
func (s SDK) Roles(ctx context.Context) (map[uuid.UUID]gen.MemberRole, error) {
	out := map[uuid.UUID]gen.MemberRole{}
	for m, err := range meadowboard.All(ctx, func(ctx context.Context, cursor *string) ([]gen.Member, nullable.Nullable[string], error) {
		limit := 100
		res, err := s.Client.ListMembersWithResponse(ctx, &gen.ListMembersParams{Cursor: cursor, Limit: &limit})
		if err == nil {
			err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
		}
		if err != nil {
			return nil, nil, err
		}
		if res.JSON200 == nil {
			return nil, nil, fmt.Errorf("list members: unexpected response %s", res.Status())
		}
		return res.JSON200.Members, res.JSON200.NextCursor, nil
	}) {
		if err != nil {
			return nil, err
		}
		out[m.Actor.Id] = m.Role
	}
	return out, nil
}

// Project implements API.
func (s SDK) Project(ctx context.Context, id uuid.UUID) (*gen.ProjectDetail, error) {
	res, err := s.Client.GetProjectWithResponse(ctx, id)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("get project: unexpected response %s", res.Status())
	}
	return res.JSON200, nil
}
