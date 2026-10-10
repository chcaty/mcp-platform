package mcpconformance

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Check uses the official conformance check status vocabulary. The scenario
// and check IDs come from the pinned upstream source, not a platform rubric.
type Check struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Status         string          `json:"status"`
	Timestamp      string          `json:"timestamp"`
	SpecReferences []SpecReference `json:"specReferences,omitempty"`
	Source         *CheckSource    `json:"source,omitempty"`
	ErrorMessage   string          `json:"errorMessage,omitempty"`
	Details        map[string]any  `json:"details,omitempty"`
}

type SpecReference struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type CheckSource struct {
	IntroducedIn string `json:"introducedIn"`
}

// RunInventory ports the official tools-list, resources-list, and prompts-list
// server scenarios. It uses only read-only requests. The caller owns the SDK
// session, which has already completed protocol negotiation.
func RunInventory(ctx context.Context, session *mcp.ClientSession, version string) []Check {
	if session == nil {
		return []Check{failure("connection", "Connection", "MCP session is required", "nil client session")}
	}
	checks := runToolsList(ctx, session, version)
	checks = append(checks, runResourcesList(ctx, session), runPromptsList(ctx, session))
	return checks
}

func runToolsList(ctx context.Context, session *mcp.ClientSession, version string) []Check {
	result, err := session.ListTools(ctx, nil)
	if err != nil {
		return []Check{failure("tools-list", "ToolsList", "Server lists available tools with valid structure", "Failed: "+err.Error())}
	}
	var problems []string
	if result == nil || result.Tools == nil {
		problems = append(problems, "Missing tools array")
	} else {
		for index, tool := range result.Tools {
			if tool == nil || tool.Name == "" {
				problems = append(problems, fmt.Sprintf("Tool %d: missing name", index))
			}
			if tool == nil || tool.Description == "" {
				problems = append(problems, fmt.Sprintf("Tool %d: missing description", index))
			}
			if tool == nil || tool.InputSchema == nil {
				problems = append(problems, fmt.Sprintf("Tool %d: missing inputSchema", index))
			}
		}
	}
	list := newCheck("tools-list", "ToolsList", "Server lists available tools with valid structure", problems)
	if result == nil {
		return []Check{list}
	}
	list.Details = map[string]any{"toolCount": len(result.Tools), "tools": toolNames(result.Tools)}
	checks := []Check{list}
	if version >= "2025-11-25" {
		checks = append(checks, checkToolNames(result.Tools))
	}
	if version >= "2026-07-28" {
		checks = append(checks, checkToolOrder(ctx, session, result.Tools))
	}
	return checks
}

func checkToolNames(tools []*mcp.Tool) Check {
	check := Check{ID: "tools-name-format", Name: "ToolsNameFormat",
		Description: "Tool names SHOULD be 1-128 characters and match ^[A-Za-z0-9_.-]+$",
		Status:      "SUCCESS", Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
	applyOfficialMetadata(&check)
	if len(tools) == 0 {
		check.Status = "INFO"
		check.ErrorMessage = "No tools advertised; nothing to validate"
		return check
	}
	var violations []string
	for i, tool := range tools {
		if tool == nil {
			violations = append(violations, fmt.Sprintf("tool[%d]: name is not a string", i))
			continue
		}
		name := tool.Name
		if len(name) < 1 || len(name) > 128 {
			violations = append(violations, fmt.Sprintf("%q: length is outside 1-128", name))
			continue
		}
		for _, c := range name {
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-' {
				continue
			}
			violations = append(violations, fmt.Sprintf("%q: contains characters outside [A-Za-z0-9_.-]", name))
			break
		}
	}
	if len(violations) > 0 {
		check.Status = "WARNING"
		check.ErrorMessage = strings.Join(violations, "; ")
	}
	check.Details = map[string]any{"toolCount": len(tools)}
	return check
}

func checkToolOrder(ctx context.Context, session *mcp.ClientSession, first []*mcp.Tool) Check {
	check := Check{ID: "tools-list-deterministic-order", Name: "ToolsListDeterministicOrder",
		Description: "Consecutive tools/list requests return the same tools in the same order",
		Timestamp:   time.Now().UTC().Format(time.RFC3339Nano)}
	applyOfficialMetadata(&check)
	orders := [][]string{toolNames(first)}
	for len(orders) < 3 {
		result, err := session.ListTools(ctx, nil)
		if err != nil || result == nil || result.Tools == nil {
			check.Status = "WARNING"
			check.ErrorMessage = "Repeated tools/list request could not be compared"
			return check
		}
		orders = append(orders, toolNames(result.Tools))
	}
	return checkToolOrderSnapshots(orders)
}

func checkToolOrderSnapshots(orders [][]string) Check {
	check := Check{ID: "tools-list-deterministic-order", Name: "ToolsListDeterministicOrder",
		Description: "Consecutive tools/list requests return the same tools in the same order",
		Timestamp:   time.Now().UTC().Format(time.RFC3339Nano)}
	applyOfficialMetadata(&check)
	check.Details = map[string]any{"probes": len(orders), "orders": orders}
	allTooShort := true
	for _, order := range orders {
		if len(order) >= 2 {
			allTooShort = false
			break
		}
	}
	if allTooShort {
		check.Status = "INFO"
		check.ErrorMessage = fmt.Sprintf("%d tool(s) advertised; nothing to compare", len(orders[0]))
		return check
	}
	baseline := nameCounts(orders[0])
	for _, order := range orders[1:] {
		if !maps.Equal(baseline, nameCounts(order)) {
			check.Status = "WARNING"
			check.ErrorMessage = "The set of tools changed between probes; ordering is untestable"
			return check
		}
		if !slices.Equal(orders[0], order) {
			check.Status = "WARNING"
			check.ErrorMessage = "The same tools were returned in a different order"
			return check
		}
	}
	check.Status = "SUCCESS"
	return check
}

func runResourcesList(ctx context.Context, session *mcp.ClientSession) Check {
	result, err := session.ListResources(ctx, nil)
	if err != nil {
		return failure("resources-list", "ResourcesList", "Server lists available resources with valid structure", "Failed: "+err.Error())
	}
	var problems []string
	if result == nil || result.Resources == nil {
		problems = append(problems, "Missing resources array")
	} else {
		for index, resource := range result.Resources {
			if resource == nil || resource.URI == "" {
				problems = append(problems, fmt.Sprintf("Resource %d: missing uri", index))
			}
			if resource == nil || resource.Name == "" {
				problems = append(problems, fmt.Sprintf("Resource %d: missing name", index))
			}
		}
	}
	check := newCheck("resources-list", "ResourcesList", "Server lists available resources with valid structure", problems)
	if result != nil {
		check.Details = map[string]any{"resourceCount": len(result.Resources)}
	}
	return check
}

func runPromptsList(ctx context.Context, session *mcp.ClientSession) Check {
	result, err := session.ListPrompts(ctx, nil)
	if err != nil {
		return failure("prompts-list", "PromptsList", "Server lists available prompts with valid structure", "Failed: "+err.Error())
	}
	var problems []string
	if result == nil || result.Prompts == nil {
		problems = append(problems, "Missing prompts array")
	} else {
		for index, prompt := range result.Prompts {
			if prompt == nil || prompt.Name == "" {
				problems = append(problems, fmt.Sprintf("Prompt %d: missing name", index))
			}
			if prompt == nil || prompt.Description == "" {
				problems = append(problems, fmt.Sprintf("Prompt %d: missing description", index))
			}
		}
	}
	check := newCheck("prompts-list", "PromptsList", "Server lists available prompts with valid structure", problems)
	if result != nil {
		check.Details = map[string]any{"promptCount": len(result.Prompts)}
	}
	return check
}

func newCheck(id, name, description string, problems []string) Check {
	check := Check{ID: id, Name: name, Description: description, Status: "SUCCESS",
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano)}
	applyOfficialMetadata(&check)
	if len(problems) > 0 {
		check.Status = "FAILURE"
		check.ErrorMessage = strings.Join(problems, "; ")
	}
	return check
}

func failure(id, name, description, message string) Check {
	return newCheck(id, name, description, []string{message})
}

func toolNames(tools []*mcp.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		if tool == nil {
			names = append(names, "<tool missing name>")
		} else {
			names = append(names, tool.Name)
		}
	}
	return names
}

func nameCounts(names []string) map[string]int {
	counts := make(map[string]int)
	for _, name := range names {
		counts[name]++
	}
	return counts
}
