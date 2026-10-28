package catalog

import (
	"strings"
	"testing"
)

func TestResolveCommitDoesNotSubstituteAnExplicitRef(t *testing.T) {
	for _, tc := range []struct{ ref, substitute string }{
		{"refs/tags/release", "refs/remotes/origin/release"},
		{"refs/heads/release", "refs/tags/release"},
		{fakeCommit, "refs/remotes/origin/" + fakeCommit},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			git := &fakeGit{resolutions: map[string]string{tc.substitute: fakeCommit}}
			if got, err := resolveCommit(git, tc.ref); err == nil {
				t.Fatalf("missing explicit ref resolved to substitute %s: %s", tc.substitute, got)
			}
		})
	}
}

func TestResolveCommitAcceptsQualifiedRemoteAndUppercaseCommit(t *testing.T) {
	for _, ref := range []string{"refs/remotes/origin/main", strings.ToUpper(fakeCommit)} {
		got, err := resolveCommit(newFakeGit(), ref)
		if err != nil || got != fakeCommit {
			t.Fatalf("resolve %s = %s, %v", ref, got, err)
		}
	}
}
