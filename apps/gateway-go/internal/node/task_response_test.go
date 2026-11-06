package node

import (
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/mcptasks"
)

func TestDownstreamTaskResponseProjection(t *testing.T) {
	const internalID, publicID = "worker-id", "signed-id"
	get := createTaskResult(internalID)
	get["resultType"] = "complete"
	foreignGet := createTaskResult("another-id")
	foreignGet["resultType"] = "complete"
	for _, tc := range []struct {
		name, method, version, generation string
		input                             any
		wantID, wantStatus, wantErr       string
	}{
		{
			name: "V2 snapshot", method: mcptasks.MethodGet, version: mcptasks.SpecVersion,
			input: get, wantID: publicID, wantStatus: contracts.TaskStatusWorking,
		},
		{
			name: "V2 cancel ACK with extension status", method: mcptasks.MethodCancel, version: mcptasks.SpecVersion,
			input: map[string]any{"resultType": "complete", "status": "cancelled"},
		},
		{
			name: "V1 operation result with business fields", method: mcptasks.MethodResultV1, generation: "v1",
			input: map[string]any{"taskId": "business-id", "status": "completed"}, wantID: "business-id",
		},
		{
			name: "unversioned update snapshot", method: mcptasks.MethodUpdate,
			input: map[string]any{"taskId": internalID, "status": "canceled"}, wantID: publicID, wantStatus: contracts.TaskStatusCancelled,
		},
		{name: "unversioned scalar", method: mcptasks.MethodGet, input: "opaque"},
		{name: "V1 scalar", method: mcptasks.MethodResultV1, generation: "v1", input: "opaque", wantErr: "must be an object"},
		{name: "V2 scalar", method: mcptasks.MethodGet, version: mcptasks.SpecVersion, input: "opaque", wantErr: "must be an object"},
		{
			name: "V1 mismatched task", method: mcptasks.MethodCancel, generation: "v1",
			input: legacyTaskSnapshot("wrong-id", "cancelled"), wantErr: "different task ID",
		},
		{name: "V2 mismatched task", method: mcptasks.MethodGet, version: mcptasks.SpecVersion, input: foreignGet, wantErr: "different task ID"},
		{
			name: "V2 malformed snapshot", method: mcptasks.MethodGet, version: mcptasks.SpecVersion,
			input: map[string]any{"taskId": internalID}, wantErr: "Invalid downstream Tasks V2 result",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := taskResponseFor(tc.method, tc.version, tc.generation)
			reply, err := format.fromDownstream(tc.input, internalID, publicID)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || reply.observedStatus != tc.wantStatus {
				t.Fatalf("observed status = %q, error = %v", reply.observedStatus, err)
			}
			if raw, ok := tc.input.(map[string]any); ok {
				projected := reply.value.(map[string]any)
				id, hasID := projected["taskId"]
				if hasID != (tc.wantID != "") || hasID && id != tc.wantID {
					t.Fatalf("projected id = %v, present = %t", id, hasID)
				}
				if raw["taskId"] == publicID {
					t.Fatal("projection modified downstream input")
				}
			} else if reply.value != tc.input {
				t.Fatalf("scalar = %v, want %v", reply.value, tc.input)
			}
		})
	}
}
