package authz

import (
	"testing"

	"github.com/mcp-platform/contracts"
)

// TestAllowedMatrix is the access-control rule's table, moved here when the two
// data-plane copies (the MCP handler's and the task route handler's) were
// collapsed into this package: an authorisation rule is only tested once if it
// only exists once.
func TestAllowedMatrix(t *testing.T) {
	t.Parallel()
	user := allowedTestUser()
	for _, testCase := range []struct {
		name   string
		grants []contracts.AccessGrant
		user   *contracts.UserContext
		action string
		want   bool
	}{
		{"no grants", nil, user, "call", false},
		{"missing identity", allowedTestAllAccess(), nil, "call", false},
		{"authenticated wildcard", allowedTestAllAccess(), user, "call", true},
		{"action wildcard", []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"*"}}}, user, "anything", true},
		{"wrong action", []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover"}}}, user, "call", false},
		{"server mismatch", []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "*", ServerID: "other", Actions: []string{"call"}}}, user, "call", false},
		{"authenticated non-star is ignored", []contracts.AccessGrant{{SubjectType: "authenticated", SubjectID: "alice", ServerID: "*", Actions: []string{"call"}}}, user, "call", false},
		{"user by subject", []contracts.AccessGrant{{SubjectType: "user", SubjectID: "alice", ServerID: "*", Actions: []string{"call"}}}, user, "call", true},
		{"user by username", []contracts.AccessGrant{{SubjectType: "user", SubjectID: "alice", ServerID: "*", Actions: []string{"call"}}}, user, "call", true},
		{"user mismatch", []contracts.AccessGrant{{SubjectType: "user", SubjectID: "mallory", ServerID: "*", Actions: []string{"call"}}}, user, "call", false},
		{"group match", []contracts.AccessGrant{{SubjectType: "group", SubjectID: "devs", ServerID: "*", Actions: []string{"call"}}}, user, "call", true},
		{"group mismatch", []contracts.AccessGrant{{SubjectType: "group", SubjectID: "ops", ServerID: "*", Actions: []string{"call"}}}, user, "call", false},
		{"role match", []contracts.AccessGrant{{SubjectType: "role", SubjectID: "editor", ServerID: "*", Actions: []string{"call"}}}, user, "call", true},
		{"role mismatch", []contracts.AccessGrant{{SubjectType: "role", SubjectID: "admin", ServerID: "*", Actions: []string{"call"}}}, user, "call", false},
		{"unknown subject type", []contracts.AccessGrant{{SubjectType: "martian", SubjectID: "*", ServerID: "*", Actions: []string{"call"}}}, user, "call", false},
		{"one matching grant among several", []contracts.AccessGrant{
			{SubjectType: "user", SubjectID: "mallory", ServerID: "*", Actions: []string{"call"}},
			{SubjectType: "group", SubjectID: "devs", ServerID: "srv-1", Actions: []string{"call"}},
		}, user, "call", true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if got := Allowed(testCase.grants, testCase.user, "srv-1", testCase.action); got != testCase.want {
				t.Fatalf("Allowed = %v, want %v", got, testCase.want)
			}
		})
	}
}

func allowedTestUser() *contracts.UserContext {
	return &contracts.UserContext{
		Subject: "alice", Username: "alice",
		Groups: []string{"devs"}, Roles: []string{"editor"},
		Issuer: "https://issuer", Audience: []string{"mcp"},
	}
}

func allowedTestAllAccess() []contracts.AccessGrant {
	return []contracts.AccessGrant{{
		SubjectType: "authenticated", SubjectID: "*", ServerID: "*", Actions: []string{"discover", "call"},
	}}
}
