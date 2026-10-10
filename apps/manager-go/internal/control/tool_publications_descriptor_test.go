package control

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/mcpclient"
)

func TestPublicationPreservesWireDescriptorAndHashesBeforeAlias(t *testing.T) {
	t.Parallel()
	raw := []byte(`{"name":"render","title":null,"description":"","inputSchema":{"type":"object"},"annotations":{},"icons":[{"src":"https://example.test/icon.svg"}],"x-extension":{"mode":"custom"},"_meta":{"ui":{"resourceUri":"ui://report/view"}}}`)
	var tool mcpclient.Tool
	var original map[string]any
	if err := json.Unmarshal(raw, &tool); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &original); err != nil {
		t.Fatal(err)
	}
	bindings, err := ResolvePublicationBindings(contracts.ToolPublication{
		Draft: []contracts.ToolPublicationDraftBinding{{
			ExposedName: "export", SourceServerID: "reports", SourceToolName: "render",
		}},
	}, fixtureLookup(connectedSnapshot("reports", tool)))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(original)))
	if bindings[0].DescriptorSHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("source descriptor hash changed: %s", bindings[0].DescriptorSHA256)
	}
	original["name"] = "export"
	if !reflect.DeepEqual(bindings[0].Descriptor, original) {
		t.Fatalf("aliased descriptor lost wire fields: %#v", bindings[0].Descriptor)
	}
}
