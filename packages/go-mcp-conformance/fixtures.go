package mcpconformance

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RunFixtures ports five official scenarios that use fixed conformance fixture
// names. Only call this against a dedicated conformance server: tools/call can
// have side effects. The production Manager deliberately uses RunInventory.
func RunFixtures(ctx context.Context, session *mcp.ClientSession) []Check {
	if session == nil {
		return []Check{failure("connection", "Connection", "MCP session is required", "nil client session")}
	}
	return []Check{
		readFixtureResource(ctx, session, "test://static-text", false),
		readFixtureResource(ctx, session, "test://static-binary", true),
		readTemplateResource(ctx, session),
		getFixturePrompt(ctx, session, false),
		getFixturePrompt(ctx, session, true),
		getEmbeddedResourcePrompt(ctx, session),
		getImagePrompt(ctx, session),
		callFixtureTextTool(ctx, session),
		callFixtureImageTool(ctx, session),
		callFixtureAudioTool(ctx, session),
		callFixtureEmbeddedResourceTool(ctx, session),
		callFixtureMixedContentTool(ctx, session),
		callFixtureErrorTool(ctx, session),
		completeFixturePrompt(ctx, session),
	}
}

func readFixtureResource(ctx context.Context, session *mcp.ClientSession, uri string, binary bool) Check {
	id, name, description := "resources-read-text", "ResourcesReadText", "Read text resource successfully"
	if binary {
		id, name, description = "resources-read-binary", "ResourcesReadBinary", "Read binary resource successfully"
	}
	result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	content, problems := firstResourceContent(result)
	if content != nil {
		if content.URI == "" {
			problems = append(problems, "Content missing uri")
		}
		if content.MIMEType == "" {
			problems = append(problems, "Content missing mimeType")
		}
		if binary && len(content.Blob) == 0 {
			problems = append(problems, "Content missing blob field")
		}
		if !binary && content.Text == "" {
			problems = append(problems, "Content missing text field")
		}
	}
	check := newCheck(id, name, description, problems)
	check.Details = map[string]any{"uri": uri}
	if content != nil {
		check.Details["uri"] = content.URI
		check.Details["mimeType"] = content.MIMEType
		if binary {
			check.Details["hasBlob"] = len(content.Blob) > 0
		} else {
			check.Details["hasText"] = content.Text != ""
		}
	}
	return check
}

func firstResourceContent(result *mcp.ReadResourceResult) (*mcp.ResourceContents, []string) {
	switch {
	case result == nil || result.Contents == nil:
		return nil, []string{"Missing contents array", "contents array is empty"}
	case len(result.Contents) == 0:
		return nil, []string{"contents array is empty"}
	case result.Contents[0] == nil:
		return nil, []string{"First resource content is null"}
	default:
		return result.Contents[0], nil
	}
}

func getFixturePrompt(ctx context.Context, session *mcp.ClientSession, withArgs bool) Check {
	id, name, description := "prompts-get-simple", "PromptsGetSimple", "Get simple prompt successfully"
	params := &mcp.GetPromptParams{Name: "test_simple_prompt"}
	if withArgs {
		id, name, description = "prompts-get-with-args", "PromptsGetWithArgs", "Get parameterized prompt with argument substitution"
		params.Name = "test_prompt_with_arguments"
		params.Arguments = map[string]string{"arg1": "testValue1", "arg2": "testValue2"}
	}
	result, err := session.GetPrompt(ctx, params)
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if result == nil || result.Messages == nil {
		problems = append(problems, "Missing messages array")
	}
	if result == nil || len(result.Messages) == 0 {
		problems = append(problems, "messages array is empty")
	}
	if result != nil && !withArgs {
		for index, message := range result.Messages {
			if message == nil || message.Role == "" {
				problems = append(problems, "Message "+strconv.Itoa(index)+": missing role")
			}
			if message == nil || message.Content == nil {
				problems = append(problems, "Message "+strconv.Itoa(index)+": missing content")
			}
		}
	}
	if result != nil && withArgs {
		encoded, err := json.Marshal(result.Messages)
		if err != nil {
			problems = append(problems, "Could not encode prompt messages: "+err.Error())
		} else {
			for _, argument := range []string{"testValue1", "testValue2"} {
				if !strings.Contains(string(encoded), argument) {
					problems = append(problems, strings.Replace(argument, "testValue", "arg", 1)+" not substituted in prompt")
				}
			}
		}
	}
	check := newCheck(id, name, description, problems)
	if result != nil {
		check.Details = map[string]any{"messageCount": len(result.Messages)}
	}
	return check
}

func callFixtureTextTool(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "tools-call-simple-text", "ToolsCallSimpleText", "Tool returns simple text content"
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "test_simple_text"})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if result == nil || result.Content == nil {
		problems = append(problems, "Missing content array")
	}
	if result == nil || len(result.Content) == 0 {
		problems = append(problems, "content array is empty")
	}
	foundText := false
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			foundText = true
			if text.Text == "" {
				problems = append(problems, "Text content missing text field")
			}
			break
		}
	}
	if !foundText {
		problems = append(problems, "No text content found")
	}
	check := newCheck(id, name, description, problems)
	if result != nil {
		check.Details = map[string]any{"result": result}
	}
	return check
}
