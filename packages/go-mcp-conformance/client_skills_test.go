package mcpconformance

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestClientSkillsRetrievalChecks(t *testing.T) {
	for _, scenario := range []string{"sep-2640-client-no-prefetch", "sep-2640-client-verify-digest", "sep-2640-client-verify-size", "sep-2640-client-verify-frontmatter"} {
		t.Run(scenario, func(t *testing.T) {
			checks := runClientSkills(context.Background(), "2026-07-28", scenario, func(ctx context.Context, endpoint string) error {
				post := func(method string, params map[string]any, id int) error {
					payload, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
					request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
					if err != nil {
						return err
					}
					response, err := http.DefaultClient.Do(request)
					if err != nil {
						return err
					}
					defer response.Body.Close()
					return nil
				}
				if err := post("skills/list", map[string]any{}, 1); err != nil {
					return err
				}
				if scenario != "sep-2640-client-no-prefetch" {
					return post("resources/read", map[string]any{"uri": skillManifestURI}, 2)
				}
				return nil
			})
			if len(checks) != 1 || checks[0].Status != "SUCCESS" {
				t.Fatalf("checks = %+v", checks)
			}
		})
	}
}
