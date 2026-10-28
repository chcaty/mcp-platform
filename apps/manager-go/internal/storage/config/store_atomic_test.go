package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
)

func TestConfigStoreFailedMutationsStayRejected(t *testing.T) {
	mutations := map[string]func(*Store) error{
		"server": func(s *Store) error { return s.SetServer(context.Background(), "failed", testServer("Rejected")) },
		"grants": func(s *Store) error {
			return s.SetAccessGrants(context.Background(), []contracts.AccessGrant{{ServerID: "failed", SubjectType: "user", SubjectID: "failed", Actions: []string{"manage"}}})
		},
		"authentication": func(s *Store) error {
			return s.SetDownstreamAuth(context.Background(), "weather", &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:REJECTED"})
		},
		"delete": func(s *Store) error { return s.DeleteServer(context.Background(), "weather") },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			s, fake := newFakeConfigStore(t)
			mustLoadConfig(t, s)
			mustSetServer(t, s, "weather", testServer("Weather"))
			before := s.Get()
			fake.SetError(errors.New("write unavailable"))
			if err := mutate(s); err == nil {
				t.Fatal("expected persistence failure")
			}
			if !reflect.DeepEqual(s.Get(), before) {
				t.Fatal("failed mutation changed visible state")
			}
			fake.SetError(nil)
			mustSetServer(t, s, "unrelated", testServer("Unrelated"))
			got, err := s.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			before.MCPServers["unrelated"] = testServer("Unrelated")
			if !reflect.DeepEqual(got, before) {
				t.Fatal("unrelated save revived failed mutation")
			}
		})
	}
}

func TestFileConfigStoreWriteFailureRetainsCommittedState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	s := NewFile(path)
	mustLoadConfig(t, s)
	before := s.Get()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	} // rename over a directory fails even as root
	if err := s.SetServer(context.Background(), "rejected", testServer("Rejected")); err == nil {
		t.Fatal("expected rename failure")
	}
	if !reflect.DeepEqual(s.Get(), before) {
		t.Fatal("failed file write changed live state")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	mustSetServer(t, s, "accepted", testServer("Accepted"))
	got, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.MCPServers["rejected"]; ok {
		t.Fatal("later write revived failed file mutation")
	}
}

func TestConfigStoreDetachesSetterInputs(t *testing.T) {
	s := NewFile(filepath.Join(t.TempDir(), "config.json"))
	mustLoadConfig(t, s)
	server := testServer("Weather")
	server.Headers = map[string]string{"X-Test": "original"}
	server.Env = map[string]string{"TOKEN": "original"}
	server.Authentication = &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:ORIGINAL"}
	if err := s.SetServer(context.Background(), "weather", server); err != nil {
		t.Fatal(err)
	}
	auth := &contracts.DownstreamAuthentication{Type: "bearer", SecretRef: "env:ORIGINAL"}
	if err := s.SetDownstreamAuth(context.Background(), "weather", auth); err != nil {
		t.Fatal(err)
	}
	grants := []contracts.AccessGrant{{SubjectType: "user", SubjectID: "alice", ServerID: "weather", Actions: []string{"call"}}}
	if err := s.SetAccessGrants(context.Background(), grants); err != nil {
		t.Fatal(err)
	}
	before := s.Get()
	server.Headers["X-Test"] = "mutated"
	server.Env["TOKEN"] = "mutated"
	server.Authentication.SecretRef = "env:MUTATED"
	auth.SecretRef = "env:MUTATED"
	grants[0].Actions[0] = "manage"
	if !reflect.DeepEqual(s.Get(), before) {
		t.Fatal("setter retained caller-owned mutable values")
	}
}
