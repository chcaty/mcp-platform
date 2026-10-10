package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/gateway/internal/routing"
)

func TestTaskPolicyPortEnforcesEndpointScope(t *testing.T) {
	t.Parallel()
	peer := newFakeDownstream(t)
	h, reg := newHarness(t, peer, allAccess)
	codec := routing.NewTokenCodec([]string{"key"})
	h.tasks.Tokens = codec
	var forwarded atomic.Int32
	h.taskHandler = func(context.Context, []byte, *contracts.UserContext, string) []byte {
		forwarded.Add(1)
		return []byte(`{"jsonrpc":"2.0","id":1,"result":{"taskId":"kept","status":"working"}}`)
	}
	descriptor := reg.Get("srv-1").Tools[0].Descriptor
	sum := sha256.Sum256([]byte(contracts.CanonicalJSON(descriptor)))
	publication := contracts.RouteToolPublication{Revision: 1, Tools: []contracts.ToolPublicationBinding{{ExposedName: "alias", SourceServerID: "srv-1", SourceToolName: reg.Get("srv-1").Tools[0].Name, Descriptor: descriptor, DescriptorSHA256: hex.EncodeToString(sum[:])}}}
	token := func(source, grant string) string {
		id, err := codec.Encode(routing.TaskRoute{SourceServerID: source, DownstreamTaskID: "task", AuthorizationID: grant, AuditServerID: source}, testUser())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	for _, tc := range []struct {
		name, source, grant, endpoint string
		publication                   bool
		allowed                       bool
	}{
		{"publication-owner", "srv-1", "publication:selected", "selected", true, true},
		{"other-publication", "srv-1", "publication:sibling", "selected", true, false},
		{"aggregate-token-at-publication", "srv-1", "srv-1", "selected", true, false},
		{"server-owner", "srv-1", "srv-1", "srv-1", false, true},
		{"other-server", "srv-1", "srv-1", "srv-2", false, false},
		{"publication-token-at-server", "srv-1", "publication:selected", "srv-1", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			params := fmt.Sprintf(`{"taskId":%q}`, token(tc.source, tc.grant))
			before := forwarded.Load()
			var response map[string]any
			if tc.publication {
				response = serveTestPublication(t, h, publication, tc.endpoint, "tasks/get", params, false)
			} else {
				_, response = doServe(t, h, "tasks/get", `{"jsonrpc":"2.0","id":1,"method":"tasks/get","params":`+params+`}`, testUser(), "request", tc.endpoint)
			}
			if (response["error"] == nil) != tc.allowed || (forwarded.Load() > before) != tc.allowed {
				t.Fatalf("scope leaked before policy port: %#v", response)
			}
		})
	}
	// A publication that no longer matches its source must reject task access
	// before the delegated port can run, just as it rejects tools/call.
	publication.Tools[0].DescriptorSHA256 = "changed"
	before := forwarded.Load()
	response := serveTestPublication(t, h, publication, "selected", "tasks/get", fmt.Sprintf(`{"taskId":%q}`, token("srv-1", "publication:selected")), false)
	if response["error"] == nil || forwarded.Load() != before {
		data, _ := json.Marshal(response)
		t.Fatalf("invalidated publication reached task port: %s", data)
	}
}
