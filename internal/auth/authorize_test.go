package auth

import (
	"fmt"
	"testing"

	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
)

const (
	teamA, teamB           = 1, 2
	projA1, projA2, projB1 = 10, 11, 20
	devAID, dbaAID, devBID = 100, 101, 200
	dbaBID                 = 201
)

var (
	devA   = Principal{Kind: PrincipalSession, UserID: devAID, Roles: map[int64]string{teamA: store.RoleDeveloper}}
	dbaA   = Principal{Kind: PrincipalSession, UserID: dbaAID, Roles: map[int64]string{teamA: store.RoleDBA}}
	agentA = Principal{Kind: PrincipalToken, UserID: dbaAID, TokenID: 1, TokenProject: projA1, Scope: store.ScopeAgentPropose,
		Roles: map[int64]string{teamA: store.RoleDBA}} // owned by a DBA: scope still wins (Z-AC6)
	tokDevA = Principal{Kind: PrincipalToken, UserID: devAID, TokenID: 2, TokenProject: projA1, Scope: store.ScopeHuman,
		Roles: map[int64]string{teamA: store.RoleDeveloper}}
	devB = Principal{Kind: PrincipalSession, UserID: devBID, Roles: map[int64]string{teamB: store.RoleDeveloper}}
	dbaB = Principal{Kind: PrincipalSession, UserID: dbaBID, Roles: map[int64]string{teamB: store.RoleDBA}}

	resA1      = Resource{Exists: true, ProjectID: projA1, TeamID: teamA, OwnerID: 999}
	resA2      = Resource{Exists: true, ProjectID: projA2, TeamID: teamA, OwnerID: 999}
	resB1      = Resource{Exists: true, ProjectID: projB1, TeamID: teamB, OwnerID: 999}
	resMissing = Resource{}
)

const (
	ok    = ""
	role  = policy.CodeRoleRequiredDBA
	scope = policy.CodeScopeDenied
	noApp = policy.CodeAgentTokensCannotApprove
	nf    = policy.CodeNotFound
)

// matrix is the authz spec's scope matrix for a resource the principal's team owns
// (the agent token's own project). Columns: developer session, DBA session,
// agent:propose token, human token of a developer.
var matrix = map[Route][4]string{
	RouteProjectRead:     {ok, ok, ok, ok},
	RouteProjectWrite:    {ok, ok, scope, ok},
	RouteConnectionList:  {ok, ok, scope, ok},
	RouteConnectionWrite: {role, ok, scope, role},
	RouteBudgetRead:      {ok, ok, ok, ok},
	RouteBudgetSet:       {role, ok, scope, role},
	RouteChangePropose:   {ok, ok, ok, ok},
	RouteChangeRead:      {ok, ok, ok, ok},
	RouteChangeDelete:    {ok, ok, scope, ok}, // author or DBA and drafts only: checked by the policy layer
	RouteDecide:          {role, ok, noApp, role},
	RouteApply:           {role, ok, scope, role},
	RouteTokenCreate:     {ok, ok, scope, ok},
	RouteTokenRevoke:     {role, ok, scope, role}, // someone else's token; own token below
	RouteAuditRead:       {role, ok, scope, role},
	RouteAdmin:           {nf, nf, scope, nf}, // no HTTP route for teams, users, roles
}

func got(p Principal, r Route, res Resource) string {
	err := Authorize(p, r, res)
	if err == nil {
		return ok
	}
	return err.(*policy.Error).Code
}

func TestScopeMatrix_Table(t *testing.T) {
	principals := [4]struct {
		name string
		p    Principal
	}{{"developer", devA}, {"dba", dbaA}, {"agent", agentA}, {"human-token", tokDevA}}
	for _, r := range AllRoutes {
		row, has := matrix[r]
		if !has {
			t.Errorf("route %s has no row in the scope matrix test", r)
			continue
		}
		for i, pr := range principals {
			t.Run(fmt.Sprintf("%s/%s", r, pr.name), func(t *testing.T) {
				if g := got(pr.p, r, resA1); g != row[i] {
					t.Fatalf("Authorize = %q, want %q", g, row[i])
				}
			})
		}
	}
	if len(matrix) != len(AllRoutes) {
		t.Fatalf("matrix has %d rows, AllRoutes %d", len(matrix), len(AllRoutes))
	}
}

func TestScopeMatrix_OwnToken(t *testing.T) {
	own := resA1
	own.OwnerID = devAID
	if g := got(devA, RouteTokenRevoke, own); g != ok {
		t.Fatalf("developer revoking own token: %q", g)
	}
	if g := got(tokDevA, RouteTokenRevoke, own); g != ok {
		t.Fatalf("human token revoking its owner's token: %q", g)
	}
	own.OwnerID = dbaAID
	if g := got(agentA, RouteTokenRevoke, own); g != scope {
		t.Fatalf("agent revoking its owner's token: %q", g)
	}
}

// Z-AC1, Z-AC2: every resource route answers 404 across teams; positive
// controls on both accounts must pass or the test fails.
func TestScopeMatrix_IDOR(t *testing.T) {
	for _, r := range AllRoutes {
		if r == RouteAdmin {
			continue
		}
		t.Run(string(r), func(t *testing.T) {
			for name, p := range map[string]Principal{"devA": devA, "dbaA": dbaA, "agentA": agentA, "tokDevA": tokDevA} {
				if g := got(p, r, resB1); g != nf {
					t.Errorf("%s on team B resource: %q, want not_found", name, g)
				}
				if g := got(p, r, resMissing); g != nf {
					t.Errorf("%s on missing resource: %q, want not_found", name, g)
				}
			}
			for name, p := range map[string]Principal{"devB": devB, "dbaB": dbaB} {
				if g := got(p, r, resA1); g != nf {
					t.Errorf("%s on team A resource: %q, want not_found", name, g)
				}
			}
			// positive controls: the same route works for each team on its own data
			pairs := []struct {
				name     string
				p        Principal
				res      Resource
				expected string
			}{
				{"devA on A", devA, resA1, matrix[r][0]},
				{"dbaA on A", dbaA, resA1, matrix[r][1]},
				{"devB on B", devB, resB1, matrix[r][0]},
				{"dbaB on B", dbaB, resB1, matrix[r][1]},
			}
			for _, c := range pairs {
				if g := got(c.p, r, c.res); g != c.expected {
					t.Errorf("positive control %s: %q, want %q", c.name, g, c.expected)
				}
			}
		})
	}
}

// Z-AC5: tokens are limited to their project, even within their team.
func TestScopeMatrix_TokenOtherProject404(t *testing.T) {
	for _, r := range AllRoutes {
		if r == RouteAdmin {
			continue
		}
		for name, p := range map[string]Principal{"agent": agentA, "human-token": tokDevA} {
			if g := got(p, r, resA2); g != nf {
				t.Errorf("%s %s on other project of its team: %q, want not_found", name, r, g)
			}
		}
		if g := got(devA, r, resA2); g != matrix[r][0] {
			t.Errorf("developer session %s on second project: %q, want %q", r, g, matrix[r][0])
		}
	}
}

func TestScopeMatrix_UnknownRouteAndNoRoles(t *testing.T) {
	if g := got(agentA, Route("teams.delete"), resA1); g != scope {
		t.Fatalf("agent on unknown route: %q", g)
	}
	if g := got(dbaA, Route("teams.delete"), resA1); g != nf {
		t.Fatalf("human on unknown route: %q", g)
	}
	revoked := Principal{Kind: PrincipalSession, UserID: devAID} // role revoked: roles are read per request
	if g := got(revoked, RouteProjectRead, resA1); g != nf {
		t.Fatalf("user without roles: %q", g)
	}
	if g := got(Principal{}, RouteProjectRead, resA1); g != policy.CodeUnauthenticated {
		t.Fatalf("anonymous: %q", g)
	}
}
