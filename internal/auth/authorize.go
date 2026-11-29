package auth

import (
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/internal/store"
)

// PrincipalKind is how a request authenticated.
type PrincipalKind string

const (
	PrincipalSession PrincipalKind = "session"
	PrincipalToken   PrincipalKind = "token"
)

// Principal is an authenticated caller. Roles are loaded per request (team id
// → role), so a revoked role takes effect on the next request.
type Principal struct {
	Kind         PrincipalKind
	UserID       int64 // the user, or the token's owner
	TokenID      int64
	TokenProject int64  // tokens act only in this project
	Scope        string // tokens: human | agent:propose
	Roles        map[int64]string
}

// IsAgent reports whether p is an agent:propose token.
func (p Principal) IsAgent() bool {
	return p.Kind == PrincipalToken && p.Scope == store.ScopeAgentPropose
}

// Actor converts p for the store.
func (p Principal) Actor(requestID string) store.Actor {
	a := store.Actor{Kind: store.ActorUser, UserID: p.UserID, RequestID: requestID}
	if p.Kind == PrincipalToken {
		a.Kind, a.TokenID, a.TokenProject, a.Agent = store.ActorToken, p.TokenID, p.TokenProject, p.IsAgent()
	}
	return a
}

// Route is a row of the authz scope matrix. Every REST route and MCP tool maps to one.
type Route string

const (
	RouteProjectRead     Route = "project.read"     // list / read projects of own teams
	RouteProjectWrite    Route = "project.write"    // create, update, delete project
	RouteConnectionList  Route = "connection.list"  // DSN masked
	RouteConnectionWrite Route = "connection.write" // create, update, delete connection
	RouteBudgetRead      Route = "budget.read"
	RouteBudgetSet       Route = "budget.set"
	RouteChangePropose   Route = "change.propose" // create / edit change request, lint, rehearse, attack
	RouteChangeRead      Route = "change.read"    // read changes, plans, proofs
	RouteChangeDelete    Route = "change.delete"  // delete a draft (author or DBA; policy layer)
	RouteDecide          Route = "change.decide"  // approve, approve with exception, reject
	RouteApply           Route = "change.apply"   // P2, lab only
	RouteTokenCreate     Route = "token.create"
	RouteTokenRevoke     Route = "token.revoke"
	RouteAuditRead       Route = "audit.read"
	RouteAdmin           Route = "admin" // teams, users, roles: no HTTP route
)

// AllRoutes lists every matrix row; tests require a row per route.
var AllRoutes = []Route{
	RouteProjectRead, RouteProjectWrite, RouteConnectionList, RouteConnectionWrite, RouteBudgetRead, RouteBudgetSet,
	RouteChangePropose, RouteChangeRead, RouteChangeDelete, RouteDecide, RouteApply, RouteTokenCreate, RouteTokenRevoke, RouteAuditRead,
	RouteAdmin,
}

// Resource is what a route acts on, as loaded by the adapter: the project it
// belongs to and its team. Exists=false for an id that does not exist.
type Resource struct {
	Exists    bool
	ProjectID int64
	TeamID    int64
	OwnerID   int64 // tokens: the token's owner (revoke)
}

// agentAllowed is the deny-by-default allowlist of agent:propose tokens.
var agentAllowed = map[Route]bool{
	RouteProjectRead: true, RouteBudgetRead: true, RouteChangePropose: true, RouteChangeRead: true,
}

// dbaOnly are the actions that need role dba in the resource's team.
var dbaOnly = map[Route]bool{
	RouteConnectionWrite: true, RouteBudgetSet: true, RouteDecide: true, RouteApply: true, RouteAuditRead: true,
}

var resourceRoutes = func() map[Route]bool {
	m := map[Route]bool{}
	for _, r := range AllRoutes {
		if r != RouteAdmin {
			m[r] = true
		}
	}
	return m
}()

// Authorize applies the authz scope matrix. It is middleware-agnostic: the
// adapter authenticates, loads the resource's project and team, and calls it.
// Order: routes without a resource (admin, unknown) → scope_denied for agents,
// not_found for humans; then visibility (foreign, other project for a token,
// missing → not_found); then the agent allowlist (approve routes →
// agent_tokens_cannot_approve, others → scope_denied); then role
// (role_required_dba). Action rules (R01–R07) follow in the policy layer.
func Authorize(p Principal, r Route, res Resource) error {
	if p.UserID == 0 {
		return policy.Refuse(policy.CodeUnauthenticated)
	}
	if !resourceRoutes[r] {
		if p.IsAgent() {
			return policy.Refuse(policy.CodeScopeDenied)
		}
		return policy.Refuse(policy.CodeNotFound)
	}
	teamRole := p.Roles[res.TeamID]
	if !res.Exists || teamRole == "" || (p.Kind == PrincipalToken && res.ProjectID != p.TokenProject) {
		return policy.Refuse(policy.CodeNotFound)
	}
	if p.IsAgent() && !agentAllowed[r] {
		if r == RouteDecide {
			return policy.Refuse(policy.CodeAgentTokensCannotApprove)
		}
		return policy.Refuse(policy.CodeScopeDenied)
	}
	if dbaOnly[r] && teamRole != store.RoleDBA {
		return policy.Refuse(policy.CodeRoleRequiredDBA)
	}
	if r == RouteTokenRevoke && res.OwnerID != p.UserID && teamRole != store.RoleDBA {
		return policy.Refuse(policy.CodeRoleRequiredDBA)
	}
	return nil
}
