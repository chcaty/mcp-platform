package adminapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/mcp-platform/manager/internal/foundation/logreader"
)

func TestHistoryPagingQueryValidation(t *testing.T) {
	f := newAPIFixture(t, false)
	for _, path := range []string{"/api/builds", "/api/deployments"} {
		for _, q := range []string{"limit=0", "limit=1001", "limit=oops", "offset=-1", "offset=10001"} {
			w := do(t, f.api, "GET", path+"?"+q, "")
			if w.Code != 400 {
				t.Fatalf("%s?%s got%d", path, q, w.Code)
			}
		}
		w := do(t, f.api, "GET", path+"?repoId=repo-1&limit=1&offset=0", "")
		if w.Code != 200 || len(decodeArray(t, w)) != 1 {
			t.Fatalf("%s page: %d %s", path, w.Code, w.Body.String())
		}
		w = do(t, f.api, "GET", path+"?repoId=other&limit=1", "")
		if w.Code != 200 || len(decodeArray(t, w)) != 0 {
			t.Fatalf("repo filter: %d %s", w.Code, w.Body.String())
		}
	}
}
func TestLogCursorWireContractAndCompatibility(t *testing.T) {
	f := newAPIFixture(t, false)
	for _, path := range []string{"/api/builds/job-1/log", "/api/deployments/dep-1/log"} {
		for _, q := range []string{"byteOffset=-1", "byteOffset=x", "byteOffset=0&lineOffset=-2", "generation=x"} {
			w := do(t, f.api, "GET", path+"?"+q, "")
			if w.Code != 400 {
				t.Fatalf("%s?%s got%d", path, q, w.Code)
			}
		}
		w := do(t, f.api, http.MethodGet, path+"?byteOffset=0&lines=1", "")
		if w.Code != 200 {
			t.Fatalf("cursor %d %s", w.Code, w.Body.String())
		}
		var page logreader.Page
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Lines) != 1 || page.Cursor.Generation == "" || page.Cursor.ByteOffset <= 0 || !page.HasMore {
			t.Fatalf("first page %+v", page)
		}
		q := fmt.Sprintf("?byteOffset=%d&lineOffset=%d&generation=%s&lines=1", page.Cursor.ByteOffset, page.Cursor.LineOffset, page.Cursor.Generation)
		next := do(t, f.api, "GET", path+q, "")
		if next.Code != 200 {
			t.Fatal(next.Body.String())
		}
		var second logreader.Page
		_ = json.Unmarshal(next.Body.Bytes(), &second)
		if len(second.Lines) != 1 || second.Lines[0] == page.Lines[0] {
			t.Fatalf("next page %+v", second)
		}
		legacy := do(t, f.api, "GET", path+"?offset=0&lines=1", "")
		if legacy.Code != 200 || decodeObject(t, legacy)["total"] == nil {
			t.Fatalf("legacy %d %s", legacy.Code, legacy.Body.String())
		}
	}
}
