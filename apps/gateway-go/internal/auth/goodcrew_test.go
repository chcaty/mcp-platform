package auth

import (
	"errors"
	"testing"
)

func TestGoodCrewTokenFromMCPBody(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{name: "single message", body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"token":"t1"}}}`, want: "t1"},
		{name: "trimmed", body: `{"params":{"_meta":{"token":"  t1  "}}}`, want: "t1"},
		{name: "batch agrees", body: `[{"params":{"_meta":{"token":"t2"}}},{"params":{"_meta":{"token":"t2"}}}]`, want: "t2"},
		{name: "batch conflicts", body: `[{"params":{"_meta":{"token":"t2"}}},{"params":{"_meta":{"token":"t3"}}}]`, wantErr: true},
		{name: "no meta", body: `{"params":{"name":"x"}}`},
		{name: "no params", body: `{"jsonrpc":"2.0","id":1}`},
		{name: "empty token", body: `{"params":{"_meta":{"token":""}}}`},
		{name: "blank token", body: `{"params":{"_meta":{"token":"   "}}}`},
		{name: "invalid json", body: `{not json`},
		{name: "empty body", body: ``},
		{name: "batch with empty token only", body: `[{"params":{"_meta":{"token":""}}}]`},
		{name: "scalar document", body: `5`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := GoodCrewTokenFromMCPBody([]byte(tc.body))
			if tc.wantErr {
				if !errors.Is(err, ErrConflictingGoodCrewTokens) {
					t.Fatalf("error = %v, want ErrConflictingGoodCrewTokens", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("GoodCrewTokenFromMCPBody: %v", err)
			}
			if got != tc.want {
				t.Fatalf("GoodCrewTokenFromMCPBody = %q, want %q", got, tc.want)
			}
		})
	}
}
