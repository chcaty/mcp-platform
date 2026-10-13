package metrics

import (
	"strings"
	"testing"
)

// TestRenderExpositionMatchesNode pins the metric names, labels and ordering
// against the removed apps/gateway/src/metrics.ts. These names are what the Helm autoscaler
// and the existing dashboards query: renaming them silently breaks scaling and
// alerting without failing any Go test.
func TestRenderExpositionMatchesNode(t *testing.T) {
	t.Parallel()
	out := Render(&Input{
		Revision:            "7",
		TaskStoreEnabled:    true,
		TaskCountsAvailable: true,
		ActiveTasks:         []TaskCount{{ServerID: "srv-b", Value: 3}},
		Servers: []ServerMetrics{
			{ServerID: "srv-a", ReadyPods: 2, DrainingPods: 1, Connected: true},
			{ServerID: "srv-b", ReadyPods: 0, DrainingPods: 0, Connected: false},
		},
	})

	want := []string{
		"# HELP mcp_gateway_up Whether this Gateway process is serving requests.",
		"# TYPE mcp_gateway_up gauge",
		"mcp_gateway_up 1",
		"# HELP mcp_gateway_task_store_enabled Whether task state is shared through a database (1) or local to this process (0).",
		"# TYPE mcp_gateway_task_store_enabled gauge",
		"mcp_gateway_task_store_enabled 1",
		"# HELP mcp_gateway_route_revision Revision of the route snapshot currently applied.",
		"# TYPE mcp_gateway_route_revision gauge",
		"mcp_gateway_route_revision 1",
		"# HELP mcp_gateway_route_revision_info Route snapshot revision as a label.",
		"# TYPE mcp_gateway_route_revision_info gauge",
		`mcp_gateway_route_revision_info{revision="7"} 1`,
		`mcp_active_tasks{server_id="srv-a"} 0`,
		`mcp_active_tasks{server_id="srv-b"} 3`,
		`mcp_server_ready_replicas{server_id="srv-a"} 2`,
		`mcp_server_ready_replicas{server_id="srv-b"} 0`,
		`mcp_server_draining_replicas{server_id="srv-a"} 1`,
		`mcp_server_draining_replicas{server_id="srv-b"} 0`,
		`mcp_server_downstream_connected{server_id="srv-a"} 1`,
		`mcp_server_downstream_connected{server_id="srv-b"} 0`,
	}
	for _, line := range want {
		if !strings.Contains(out, line) {
			t.Errorf("exposition missing %q:\n%s", line, out)
		}
	}
	for _, gone := range []string{"mcp_gateway_revision ", "mcp_server_ready{", "mcp_server_pods{"} {
		if strings.Contains(out, gone) {
			t.Errorf("exposition still contains the old series %q:\n%s", gone, out)
		}
	}

	// A server with no active task must still get an explicit 0: a series that
	// vanishes with the last task leaves the autoscaler fetching nothing and
	// stuck at its current size.
	if strings.Index(out, `mcp_active_tasks{server_id="srv-a"} 0`) >
		strings.Index(out, `mcp_active_tasks{server_id="srv-b"} 3`) {
		t.Errorf("active-task series must be sorted by server_id:\n%s", out)
	}
}

func TestRenderTaskListenPressure(t *testing.T) {
	out := Render(&Input{TaskListen: &TaskListenMetrics{
		Active: 3, Reads: 41, ReadErrors: 2, Rejected: 1,
	}})
	for _, sample := range []string{
		"mcp_task_listen_active 3",
		"mcp_task_listen_reads_total 41",
		"mcp_task_listen_read_errors_total 2",
		"mcp_task_listen_rejected_total 1",
	} {
		if !strings.Contains(out, sample) {
			t.Fatalf("missing %q in metrics:\n%s", sample, out)
		}
	}
}

// TestRenderOmitsActiveTasksWhenStoreUnreadable pins the safety rule: an absent
// metric makes the autoscaler hold its size, whereas a fabricated 0 would scale
// a busy deployment down to its minimum during a database outage.
func TestRenderOmitsActiveTasksWhenStoreUnreadable(t *testing.T) {
	t.Parallel()
	out := Render(&Input{
		Revision:            "1",
		TaskStoreEnabled:    true,
		TaskCountsAvailable: false,
		ActiveTasks:         []TaskCount{{ServerID: "srv-a", Value: 4}},
		Servers:             []ServerMetrics{{ServerID: "srv-a", ReadyPods: 1, Connected: true}},
	})
	if strings.Contains(out, "mcp_active_tasks") {
		t.Fatalf("active tasks must be omitted when the store could not be read:\n%s", out)
	}
	// The rest of the exposition is still served.
	if !strings.Contains(out, `mcp_server_downstream_connected{server_id="srv-a"} 1`) {
		t.Fatalf("the remaining series must still render:\n%s", out)
	}
}

// TestRenderNoServersOmitsPerServerFamilies pins the gauge() behaviour: a family
// with no series is omitted rather than emitted with only its HELP/TYPE lines.
func TestRenderNoServersOmitsPerServerFamilies(t *testing.T) {
	t.Parallel()
	out := Render(&Input{})
	for _, gone := range []string{"mcp_server_ready_replicas", "mcp_active_tasks", "mcp_gateway_route_revision"} {
		if strings.Contains(out, gone) {
			t.Errorf("%s must be omitted when there is nothing to report:\n%s", gone, out)
		}
	}
	if !strings.Contains(out, "mcp_gateway_up 1") || !strings.Contains(out, "mcp_gateway_task_store_enabled 0") {
		t.Fatalf("process-level series must always render:\n%s", out)
	}
}

// TestRenderEscapesLabelValues covers the escaping Prometheus requires: an
// unescaped quote or newline produces an unparsable exposition.
func TestRenderEscapesLabelValues(t *testing.T) {
	t.Parallel()
	out := Render(&Input{
		Revision: `a"b\c` + "\n",
		Servers:  []ServerMetrics{{ServerID: `srv"1`, Connected: true}},
	})
	if !strings.Contains(out, `mcp_gateway_route_revision_info{revision="a\"b\\c\n"} 1`) {
		t.Errorf("revision label not escaped:\n%s", out)
	}
	if !strings.Contains(out, `mcp_server_downstream_connected{server_id="srv\"1"} 1`) {
		t.Errorf("server_id label not escaped:\n%s", out)
	}
}

// TestRenderFormatIsPrometheus checks the basic exposition shape: every metric
// family is preceded by its HELP/TYPE lines and samples are `name value`.
func TestRenderFormatIsPrometheus(t *testing.T) {
	t.Parallel()
	out := Render(&Input{
		Revision: "1",
		Servers:  []ServerMetrics{{ServerID: "s", ReadyPods: 1, Connected: true}},
	})
	if !strings.HasPrefix(out, "# HELP mcp_gateway_up") {
		t.Fatalf("output must start with the process-level HELP line:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "mcp_") {
			t.Fatalf("unexpected sample line %q", line)
		}
	}
}

// TestRenderHELPAndTYPELinesAreWellFormed pins the shape of the two header lines
// of every family: `# HELP <name> <help text>` and `# TYPE <name> <gauge|counter>`.
//
// The surrounding tests assert with strings.Contains, so they never noticed when
// a refactor transposed the name and help arguments and produced
// `# HELP mcp_active_tasks gauge` — a family whose help text is a bare type word
// and whose TYPE line carries the help. Prometheus would still parse it, and the
// autoscaler would still scrape it, so only an assertion on the line shape can
// catch it.
func TestRenderHELPAndTYPELinesAreWellFormed(t *testing.T) {
	t.Parallel()
	out := Render(&Input{
		Revision:            "1",
		TaskStoreEnabled:    true,
		TaskCountsAvailable: true,
		ActiveTasks:         []TaskCount{{ServerID: "s", Value: 1}},
		Servers:             []ServerMetrics{{ServerID: "s", ReadyPods: 1, Connected: true}},
		Admission:           &AdmissionMetrics{Mode: "observe", Rejected: map[string]int{"s": 1}},
	})

	names := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "# HELP "):
			rest := strings.TrimPrefix(line, "# HELP ")
			name, help, found := strings.Cut(rest, " ")
			if !found || name == "" || help == "" {
				t.Errorf("malformed HELP line: %q", line)
				continue
			}
			// The help text must be prose, never a bare metric type: that is what
			// an argument transposition produces.
			if help == "gauge" || help == "counter" {
				t.Errorf("HELP line carries a type word as its help text: %q", line)
			}
			if !strings.HasPrefix(name, "mcp_") {
				t.Errorf("HELP line names a series outside the mcp_ namespace: %q", line)
			}
		case strings.HasPrefix(line, "# TYPE "):
			rest := strings.TrimPrefix(line, "# TYPE ")
			name, kind, found := strings.Cut(rest, " ")
			if !found || name == "" {
				t.Errorf("malformed TYPE line: %q", line)
				continue
			}
			if kind != "gauge" && kind != "counter" {
				t.Errorf("TYPE line must end in gauge or counter, got %q", line)
			}
			names[name] = true
		}
	}
	if len(names) == 0 {
		t.Fatal("no TYPE lines found; the exposition is not being rendered")
	}
}

// TestRenderEveryFamilyHasBothHeaderLines pins that a family's HELP and TYPE
// lines stay in that order and describe the same family: a transposed argument
// list can otherwise pair a name with the wrong help text without failing the
// Contains-based tests above.
func TestRenderEveryFamilyHasBothHeaderLines(t *testing.T) {
	t.Parallel()
	out := Render(&Input{
		Revision:            "1",
		TaskCountsAvailable: true,
		ActiveTasks:         []TaskCount{{ServerID: "s", Value: 1}},
		Servers:             []ServerMetrics{{ServerID: "s", ReadyPods: 1}},
	})
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "# HELP ") {
			continue
		}
		name := strings.Fields(line)[2]
		if i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "# TYPE ") {
			t.Fatalf("HELP line for %s is not immediately followed by its TYPE line", name)
		}
		typeFields := strings.Fields(lines[i+1])
		if len(typeFields) != 4 || typeFields[2] != name {
			t.Errorf("TYPE line %q does not follow its HELP line for %s", lines[i+1], name)
		}
	}
}
