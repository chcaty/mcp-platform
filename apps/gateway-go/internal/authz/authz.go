// Package authz holds the data plane's access-control rule.
//
// Both the MCP handler (which authorises a proxied call) and the node's task
// route handler (which authorises a follow-up poll) resolve the same grant list,
// so the rule lives in one place: two copies of an authorisation rule are two
// rules, and the second one drifts. The Node Gateway keeps its single
// implementation in the removed apps/gateway/src/access-control.ts for the same reason.
package authz

import "github.com/mcp-platform/contracts"

// Allowed reports whether any grant authorises action on serverID for user.
//
// A grant matches when its action list contains the action or "*", its server
// pattern is the server or "*", and its subject matches the user:
//
//   - `authenticated` matches only the "*" subject id, so a grant naming one user
//     under that type is not a wildcard;
//   - `user` matches the subject or the username;
//   - `group` and `role` match membership.
//
// An unknown subject type never matches, so a grant the platform cannot evaluate
// cannot accidentally authorise anything.
func Allowed(grants []contracts.AccessGrant, user *contracts.UserContext, serverID, action string) bool {
	if user == nil {
		return false
	}
	for _, grant := range grants {
		if !matchesAction(grant.Actions, action) {
			continue
		}
		if !matchesServer(grant.ServerID, serverID) {
			continue
		}
		if matchesSubject(grant, user) {
			return true
		}
	}
	return false
}

func matchesAction(actions []string, action string) bool {
	for _, candidate := range actions {
		if candidate == action || candidate == "*" {
			return true
		}
	}
	return false
}

func matchesServer(pattern, serverID string) bool {
	return pattern == "*" || pattern == serverID
}

func matchesSubject(grant contracts.AccessGrant, user *contracts.UserContext) bool {
	switch grant.SubjectType {
	case "authenticated":
		return grant.SubjectID == "*"
	case "user":
		return grant.SubjectID == user.Subject || grant.SubjectID == user.Username
	case "group":
		for _, group := range user.Groups {
			if group == grant.SubjectID {
				return true
			}
		}
	case "role":
		for _, role := range user.Roles {
			if role == grant.SubjectID {
				return true
			}
		}
	}
	return false
}
