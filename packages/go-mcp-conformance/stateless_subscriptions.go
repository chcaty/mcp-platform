package mcpconformance

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func subscriptionParams(version, filter string) map[string]any {
	return map[string]any{"_meta": statelessMeta(version, nil), "notifications": map[string]any{filter: true}}
}

func subscriptionRejected(frames []map[string]any, discoveryOK, advertised bool) (string, string) {
	if len(frames) == 0 || rpcErrorCode(frames[0]) != -32601 {
		return "", ""
	}
	if discoveryOK && !advertised {
		return "SKIPPED", "Server advertises no subscription-delivered capability"
	}
	return "FAILURE", "subscriptions/listen returned -32601 despite advertised or unknown capabilities"
}

// RunStatelessSubscriptions ports the five subscription and list-change
// checks in the official server-stateless scenario.
func RunStatelessSubscriptions(ctx context.Context, endpoint, version string, client *http.Client) []Check {
	discover, discoverErr := sendStatelessRPC(ctx, client, endpoint, version, "server/discover", nil, 910)
	caps := objectField(objectField(discover.Body, "result"), "capabilities")
	toolsCaps := objectField(caps, "tools")
	promptsCaps := objectField(caps, "prompts")
	resourceCaps := objectField(caps, "resources")
	discoveryOK := discoverErr == nil && discover.Body["result"] != nil
	advertised := toolsCaps["listChanged"] == true || promptsCaps["listChanged"] == true || resourceCaps["listChanged"] == true || resourceCaps["subscribe"] == true
	triggerTool := func(name string) (rawRPCResult, error) {
		return sendStatelessRPC(ctx, client, endpoint, version, "tools/call", map[string]any{"name": name, "arguments": map[string]any{}}, 911)
	}
	frames, streamErr := listenStatelessFrames(ctx, client, endpoint, version, "subscriptions/listen", subscriptionParams(version, "toolsListChanged"), 2, 800*time.Millisecond, func() { _, _ = triggerTool("test_trigger_tool_change") })
	rejectionStatus, rejectionMessage := subscriptionRejected(frames, discoveryOK, advertised)
	ack := newCheck("sep-2575-server-sends-subscription-ack", "ServerSendsSubscriptionAck", "notifications/subscriptions/acknowledged is first on a subscriptions/listen stream", nil)
	ack.Details = map[string]any{"frames": frames}
	if rejectionStatus != "" {
		ack.Status, ack.ErrorMessage = rejectionStatus, rejectionMessage
	} else if streamErr != nil || len(frames) == 0 {
		ack.Status, ack.ErrorMessage = "FAILURE", fmt.Sprintf("No subscription stream frames: %v", streamErr)
	} else if frames[0]["method"] != "notifications/subscriptions/acknowledged" {
		ack.Status, ack.ErrorMessage = "FAILURE", fmt.Sprintf("Expected acknowledgment first, got %v", frames[0]["method"])
	}
	tags := newCheck("sep-2575-server-tags-subscription-id", "ServerTagsSubscriptionId", "Listen-stream notifications carry _meta subscriptionId", nil)
	tags.Details = map[string]any{"frames": frames}
	if rejectionStatus != "" {
		tags.Status, tags.ErrorMessage = rejectionStatus, rejectionMessage
	} else if streamErr != nil || len(frames) == 0 {
		tags.Status, tags.ErrorMessage = "FAILURE", fmt.Sprintf("No subscription frames: %v", streamErr)
	} else {
		count := 0
		for _, frame := range frames {
			method, _ := frame["method"].(string)
			if !strings.HasPrefix(method, "notifications/") {
				continue
			}
			count++
			if objectField(objectField(frame, "params"), "_meta")["io.modelcontextprotocol/subscriptionId"] == nil {
				tags.Status, tags.ErrorMessage = "FAILURE", "Listen-stream notification missing subscriptionId"
			}
		}
		if count == 0 {
			tags.Status, tags.ErrorMessage = "FAILURE", "No notification frames to inspect"
		}
		tags.Details["inspectedNotificationCount"] = count
	}
	narrow, narrowErr := listenStatelessFrames(ctx, client, endpoint, version, "subscriptions/listen", subscriptionParams(version, "promptsListChanged"), 3, 1500*time.Millisecond, func() { _, _ = triggerTool("test_trigger_tool_change") })
	narrowStatus, narrowMessage := subscriptionRejected(narrow, discoveryOK, advertised)
	filter := newCheck("sep-2575-server-honors-notification-filter", "ServerHonorsNotificationFilter", "Server does not send notification types the client did not request", nil)
	filter.Details = map[string]any{"frames": narrow}
	if narrowStatus != "" {
		filter.Status, filter.ErrorMessage = narrowStatus, narrowMessage
	} else if narrowErr != nil || len(narrow) == 0 {
		filter.Status, filter.ErrorMessage = "FAILURE", fmt.Sprintf("No narrow subscription frames: %v", narrowErr)
	} else {
		for _, frame := range narrow {
			if frame["method"] == "notifications/tools/list_changed" {
				filter.Status, filter.ErrorMessage = "FAILURE", "Tool-list notification leaked over prompts-only subscription"
				break
			}
		}
	}
	checks := []Check{ack, tags, filter}
	for _, item := range []struct {
		capability                             map[string]any
		field, trigger, notification, id, name string
	}{
		{promptsCaps, "promptsListChanged", "test_trigger_prompt_change", "notifications/prompts/list_changed", "sep-2575-server-sends-prompts-list-changed-on-subscription", "ServerSendsPromptsListChangedOnSubscription"},
		{toolsCaps, "toolsListChanged", "test_trigger_tool_change", "notifications/tools/list_changed", "sep-2575-server-sends-tools-list-changed-on-subscription", "ServerSendsToolsListChangedOnSubscription"},
	} {
		check := newCheck(item.id, item.name, "List-changed-capable server notifies listen stream on mutation (SHOULD)", nil)
		if item.capability["listChanged"] != true {
			check.Status = "SKIPPED"
			check.Details = map[string]any{"note": "Server did not declare listChanged capability"}
			checks = append(checks, check)
			continue
		}
		var trigger rawRPCResult
		var triggerErr error
		changeFrames, err := listenStatelessFrames(ctx, client, endpoint, version, "subscriptions/listen", subscriptionParams(version, item.field), 2, 1500*time.Millisecond, func() { trigger, triggerErr = triggerTool(item.trigger) })
		check.Details = map[string]any{"frames": changeFrames}
		if triggerErr != nil || rpcErrorCode(trigger.Body) == -32601 {
			check.Status, check.ErrorMessage = "WARNING", "Diagnostic mutation tool unavailable"
			check.Details["untestable"] = true
		} else if err != nil || len(changeFrames) == 0 {
			check.Status, check.ErrorMessage = "WARNING", fmt.Sprintf("No subscription frames: %v", err)
		} else {
			found := false
			for _, frame := range changeFrames {
				if frame["method"] == item.notification {
					found = true
					break
				}
			}
			if !found {
				check.Status, check.ErrorMessage = "WARNING", "No list_changed notification arrived on the active subscription"
			}
		}
		checks = append(checks, check)
	}
	return checks
}
