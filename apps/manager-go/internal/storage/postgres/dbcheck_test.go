package postgres

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

func TestExpectedSchemaDerivesFromTheMigrationPlan(t *testing.T) {
	expectation, err := ExpectedSchema()
	if err != nil {
		t.Fatalf("ExpectedSchema: %v", err)
	}

	// Every table the migration creates must be in the expectation, or db-check
	// would quietly stop checking a table that was added later.
	for _, want := range []string{
		"mcp_platform.platform_config",
		"mcp_platform.gateway_snapshot",
		"mcp_platform.audit_event",
		"mcp_platform.task_record",
		"mcp_platform.learned_resource",
		"mcp_platform.catalog_repositories",
		"mcp_platform.catalog_checkouts",
		"mcp_platform.service_catalog",
		"mcp_platform.builds",
		"mcp_platform.deployments",
		"mcp_platform.pipelines",
		"mcp_platform.tool_publications",
		"mcp_platform.ssh_deploy_key",
		"mcp_platform.local_runtime_config",
	} {
		if !slices.Contains(expectation.Tables, want) {
			t.Errorf("expected schema does not list %s", want)
		}
	}

	// The ten payload indexes are the ones the Node.js implementation creates;
	// they are per-index checks rather than a count so a rename is caught too.
	for _, want := range []string{
		"builds_phase_idx", "builds_repo_idx", "builds_updated_idx",
		"deployments_state_idx", "deployments_repo_idx", "deployments_updated_idx",
		"pipelines_phase_idx", "service_catalog_observed_idx", "service_catalog_desired_idx",
		"catalog_checkouts_repo_idx",
		"task_record_pod_idx", "task_record_owner_idx", "task_record_expiry_idx",
		"learned_resource_expiry_idx",
		"audit_event_timestamp_idx", "audit_event_subject_idx", "audit_event_action_idx", "audit_event_server_idx",
	} {
		if _, ok := expectation.Indexes[want]; !ok {
			t.Errorf("expected schema does not list index %s", want)
		}
	}

	// Index names must be bare, or the checker would look for a name PostgreSQL
	// never creates.
	for name := range expectation.Indexes {
		if strings.Contains(name, ".") {
			t.Errorf("index %q is schema-qualified", name)
		}
	}

	if !sort.StringsAreSorted(expectation.Tables) {
		t.Error("expected tables are not sorted, which db-check's output relies on")
	}
}

func TestExpectedSchemaHasNoLegacyNames(t *testing.T) {
	expectation, err := ExpectedSchema()
	if err != nil {
		t.Fatalf("ExpectedSchema: %v", err)
	}
	for _, legacy := range []string{
		"mcp_platform.release_versions",
		"mcp_platform.repositories",
		"mcp_platform.documents",
		"mcp_platform.ssh_keys",
		"mcp_platform.mcp_learned_resource",
		"mcp_platform.audit_event_default",
	} {
		if slices.Contains(expectation.Tables, legacy) {
			t.Errorf("the expectation still contains the legacy table %s", legacy)
		}
	}
}
