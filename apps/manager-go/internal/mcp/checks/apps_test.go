package checks

import (
	"context"
	"encoding/base64"
	"testing"

	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
)

func TestNativeAppsAcceptUnlistedBlobResource(t *testing.T) {
	uri := "ui://weather/dashboard?build=1"
	tools := []mcpclient.Tool{{Name: "weather", Meta: map[string]any{"ui": map[string]any{"resourceUri": uri}}}}
	called := false
	var failed bool
	checkNativeApps(context.Background(), func(_ context.Context, gotURI string) (map[string]any, error) {
		called = true
		if gotURI != uri {
			t.Errorf("read URI = %q, want %q", gotURI, uri)
		}
		return map[string]any{"contents": []any{map[string]any{
			"uri": uri, "mimeType": mcpAppMIME,
			"blob": base64.StdEncoding.EncodeToString([]byte("<!doctype html><html></html>")),
		}}}, nil
	}, tools, nil, func(_, status, _ string) {
		failed = failed || status == "fail"
	})
	if !called || failed {
		t.Fatalf("unlisted blob resource: read = %v, failed = %v", called, failed)
	}
}

func TestNativeAppsRejectsDifferentResourceBuild(t *testing.T) {
	uri := "ui://weather/dashboard?build=2"
	tools := []mcpclient.Tool{{Name: "weather", Meta: map[string]any{"ui": map[string]any{"resourceUri": uri}}}}
	var failed bool
	checkNativeApps(context.Background(), func(context.Context, string) (map[string]any, error) {
		return map[string]any{"contents": []any{map[string]any{
			"uri": "ui://weather/dashboard?build=1", "mimeType": mcpAppMIME,
			"text": "<!doctype html><html></html>",
		}}}, nil
	}, tools, nil, func(id, status, _ string) {
		failed = failed || (id == "mcp-app-read-uri" && status == "fail")
	})
	if !failed {
		t.Fatal("resources/read returned a different build without a failure")
	}
}
