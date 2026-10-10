package mcpconformance

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callFixtureTool(ctx context.Context, session *mcp.ClientSession, id, name, description, toolName string) (*mcp.CallToolResult, Check) {
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: map[string]any{}})
	if err != nil {
		return nil, failure(id, name, description, "Failed: "+err.Error())
	}
	return result, Check{}
}

func callFixtureImageTool(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "tools-call-image", "ToolsCallImage", "Tool returns image content"
	result, failed := callFixtureTool(ctx, session, id, name, description, "test_image_content")
	if failed.ID != "" {
		return failed
	}
	var problems []string
	if result == nil || result.Content == nil {
		problems = append(problems, "Missing content array")
	}
	var image *mcp.ImageContent
	if result != nil {
		for _, content := range result.Content {
			if value, ok := content.(*mcp.ImageContent); ok {
				image = value
				break
			}
		}
	}
	if image == nil {
		problems = append(problems, "No image content found")
	} else {
		if len(image.Data) == 0 {
			problems = append(problems, "Image content missing data field")
		}
		if image.MIMEType == "" {
			problems = append(problems, "Image content missing mimeType")
		}
	}
	check := newCheck(id, name, description, problems)
	if image != nil {
		check.Details = map[string]any{"mimeType": image.MIMEType, "hasData": len(image.Data) > 0}
	}
	return check
}

func callFixtureAudioTool(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "tools-call-audio", "ToolsCallAudio", "Tool returns audio content"
	result, failed := callFixtureTool(ctx, session, id, name, description, "test_audio_content")
	if failed.ID != "" {
		return failed
	}
	var problems []string
	if result == nil || result.Content == nil {
		problems = append(problems, "Missing content array")
	}
	if result == nil || len(result.Content) == 0 {
		problems = append(problems, "content array is empty")
	}
	var audio *mcp.AudioContent
	if result != nil {
		for _, content := range result.Content {
			if value, ok := content.(*mcp.AudioContent); ok {
				audio = value
				break
			}
		}
	}
	if audio == nil {
		problems = append(problems, "No audio content found")
	} else {
		if len(audio.Data) == 0 {
			problems = append(problems, "Audio content missing data field")
		}
		if audio.MIMEType == "" {
			problems = append(problems, "Audio content missing mimeType field")
		} else if audio.MIMEType != "audio/wav" {
			problems = append(problems, fmt.Sprintf("Expected mimeType 'audio/wav', got '%s'", audio.MIMEType))
		}
	}
	check := newCheck(id, name, description, problems)
	if audio != nil {
		check.Details = map[string]any{"hasAudioContent": true, "audioDataLength": len(audio.Data)}
	}
	return check
}

func callFixtureEmbeddedResourceTool(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "tools-call-embedded-resource", "ToolsCallEmbeddedResource", "Tool returns embedded resource content"
	result, failed := callFixtureTool(ctx, session, id, name, description, "test_embedded_resource")
	if failed.ID != "" {
		return failed
	}
	var problems []string
	if result == nil || result.Content == nil {
		problems = append(problems, "Missing content array")
	}
	if result == nil || len(result.Content) == 0 {
		problems = append(problems, "content array is empty")
	}
	var embedded *mcp.EmbeddedResource
	if result != nil {
		for _, content := range result.Content {
			if value, ok := content.(*mcp.EmbeddedResource); ok {
				embedded = value
				break
			}
		}
	}
	if embedded == nil {
		problems = append(problems, "No resource content found")
	} else if embedded.Resource == nil {
		problems = append(problems, "Resource content missing resource field")
	} else {
		if embedded.Resource.URI == "" {
			problems = append(problems, "Resource missing uri field")
		}
		if embedded.Resource.MIMEType == "" {
			problems = append(problems, "Resource missing mimeType field")
		}
		if embedded.Resource.Text == "" && len(embedded.Resource.Blob) == 0 {
			problems = append(problems, "Resource missing both text and blob fields")
		}
	}
	check := newCheck(id, name, description, problems)
	if embedded != nil {
		check.Details = map[string]any{"hasResourceContent": true}
		if embedded.Resource != nil {
			check.Details["resourceUri"] = embedded.Resource.URI
		}
	}
	return check
}

func callFixtureMixedContentTool(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "tools-call-mixed-content", "ToolsCallMixedContent", "Tool returns multiple content types"
	result, failed := callFixtureTool(ctx, session, id, name, description, "test_multiple_content_types")
	if failed.ID != "" {
		return failed
	}
	var problems []string
	if result == nil || result.Content == nil {
		problems = append(problems, "Missing content array")
	}
	count := 0
	if result != nil {
		count = len(result.Content)
	}
	if count < 2 {
		problems = append(problems, "Expected multiple content items")
	}
	hasText, hasImage, hasResource := false, false, false
	contentTypes := make([]string, 0, count)
	if result != nil {
		for _, content := range result.Content {
			switch content.(type) {
			case *mcp.TextContent:
				hasText = true
				contentTypes = append(contentTypes, "text")
			case *mcp.ImageContent:
				hasImage = true
				contentTypes = append(contentTypes, "image")
			case *mcp.EmbeddedResource:
				hasResource = true
				contentTypes = append(contentTypes, "resource")
			default:
				contentTypes = append(contentTypes, "other")
			}
		}
	}
	if !hasText {
		problems = append(problems, "Missing text content")
	}
	if !hasImage {
		problems = append(problems, "Missing image content")
	}
	if !hasResource {
		problems = append(problems, "Missing resource content")
	}
	check := newCheck(id, name, description, problems)
	check.Details = map[string]any{"contentCount": count, "contentTypes": contentTypes}
	return check
}

func callFixtureErrorTool(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "tools-call-error", "ToolsCallError", "Tool returns error correctly"
	result, failed := callFixtureTool(ctx, session, id, name, description, "test_error_handling")
	if failed.ID != "" {
		return failed
	}
	var problems []string
	if result == nil || !result.IsError {
		problems = append(problems, "Tool did not return isError: true")
	} else if len(result.Content) == 0 {
		problems = append(problems, "Error result missing error message")
	} else if text, ok := result.Content[0].(*mcp.TextContent); !ok || text.Text == "" {
		problems = append(problems, "Error result missing error message")
	}
	check := newCheck(id, name, description, problems)
	if result != nil {
		check.Details = map[string]any{"result": result}
	}
	return check
}
