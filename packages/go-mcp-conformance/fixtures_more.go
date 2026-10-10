package mcpconformance

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func readTemplateResource(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "resources-templates-read", "ResourcesTemplateRead", "Read resource from template with parameter substitution"
	result, err := session.ReadResource(ctx, &mcp.ReadResourceParams{URI: "test://template/123/data"})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if result == nil || result.Contents == nil {
		problems = append(problems, "Missing contents array")
	}
	if result == nil || len(result.Contents) == 0 {
		problems = append(problems, "contents array is empty")
	}
	var content *mcp.ResourceContents
	if result != nil && len(result.Contents) > 0 {
		content = result.Contents[0]
	}
	if content != nil {
		if content.URI == "" {
			problems = append(problems, "Content missing uri")
		}
		if content.Text == "" && len(content.Blob) == 0 {
			problems = append(problems, "Content missing text or blob")
		} else if content.Text != "" && !strings.Contains(content.Text, "123") {
			problems = append(problems, "Parameter substitution not reflected in content")
		}
	}
	check := newCheck(id, name, description, problems)
	if content != nil {
		check.Details = map[string]any{"uri": content.URI}
		if content.Text != "" {
			check.Details["content"] = content.Text
		} else {
			check.Details["content"] = content.Blob
		}
	}
	return check
}

func getEmbeddedResourcePrompt(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "prompts-get-embedded-resource", "PromptsGetEmbeddedResource", "Get prompt with embedded resource"
	result, err := session.GetPrompt(ctx, &mcp.GetPromptParams{
		Name: "test_prompt_with_embedded_resource", Arguments: map[string]string{"resourceUri": "test://example-resource"},
	})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if result == nil || result.Messages == nil {
		problems = append(problems, "Missing messages array")
	}
	found := false
	if result != nil {
		for _, message := range result.Messages {
			if message != nil {
				_, found = message.Content.(*mcp.EmbeddedResource)
				if found {
					break
				}
			}
		}
	}
	if !found {
		problems = append(problems, "No embedded resource found in prompt")
	}
	check := newCheck(id, name, description, problems)
	if result != nil {
		check.Details = map[string]any{"messageCount": len(result.Messages), "messages": result.Messages}
	}
	return check
}

func getImagePrompt(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "prompts-get-with-image", "PromptsGetWithImage", "Get prompt with image content"
	result, err := session.GetPrompt(ctx, &mcp.GetPromptParams{Name: "test_prompt_with_image"})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if result == nil || result.Messages == nil {
		problems = append(problems, "Missing messages array")
	}
	found := false
	if result != nil {
		for _, message := range result.Messages {
			if message == nil {
				continue
			}
			if image, ok := message.Content.(*mcp.ImageContent); ok && len(image.Data) > 0 && image.MIMEType != "" {
				found = true
				break
			}
		}
	}
	if !found {
		problems = append(problems, "No image content found in prompt")
	}
	check := newCheck(id, name, description, problems)
	if result != nil {
		check.Details = map[string]any{"messageCount": len(result.Messages)}
	}
	return check
}

func completeFixturePrompt(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "completion-complete", "CompletionComplete", "Server responds to completion requests"
	result, err := session.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "test_prompt_with_arguments"},
		Argument: mcp.CompleteParamsArgument{Name: "arg1", Value: "test"},
	})
	if err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	var problems []string
	if result == nil {
		problems = append(problems, "Missing completion field")
	} else if result.Completion.Values == nil {
		problems = append(problems, "Missing values array in completion")
	}
	check := newCheck(id, name, description, problems)
	if result != nil {
		check.Details = map[string]any{"result": result}
	}
	return check
}
