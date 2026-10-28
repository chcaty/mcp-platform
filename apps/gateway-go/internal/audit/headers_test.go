package audit

import (
	"strings"
	"testing"
)

func TestRedactHeadersEmpty(t *testing.T) {
	t.Parallel()
	if got := RedactHeaders(nil); got != nil {
		t.Fatalf("RedactHeaders(nil) = %v, want nil", got)
	}
	if got := RedactHeaders(map[string]string{}); got != nil {
		t.Fatalf("RedactHeaders({}) = %v, want nil", got)
	}
}

func TestRedactHeadersSensitiveNames(t *testing.T) {
	t.Parallel()
	in := map[string]string{
		"Authorization":  "secret-value",
		"x-api-key":      "abc",
		"X-Api-Key":      "abc",
		"api_key":        "abc",
		"Cookie":         "sid=1",
		"Set-Cookie":     "sid=1",
		"X-Session-Id":   "sess",
		"X-Password":     "pw",
		"X-Passwd":       "pw",
		"X-Token":        "tok",
		"X-Secret":       "sec",
		"X-Credential":   "cred",
		"X-Signature":    "sig",
		"X-Custom-Token": "tok",
	}
	out := RedactHeaders(in)
	if len(out) != len(in) {
		t.Fatalf("header count changed: %v", out)
	}
	for name := range in {
		got := out[name]
		if !strings.HasPrefix(got, "[REDACTED; length=") {
			t.Fatalf("header %q not redacted: %q", name, got)
		}
		if !strings.Contains(got, "length=") {
			t.Fatalf("redaction must report the original length: %q", got)
		}
	}
}

func TestRedactHeadersKeepsAuthScheme(t *testing.T) {
	t.Parallel()
	out := RedactHeaders(map[string]string{"Authorization": "Bearer abcdef"})
	if want := "Bearer [REDACTED; length=13]"; out["Authorization"] != want {
		t.Fatalf("got %q, want %q", out["Authorization"], want)
	}
	// The scheme is preserved with the original casing of the value.
	out = RedactHeaders(map[string]string{"Authorization": "bearer abcdef"})
	if want := "bearer [REDACTED; length=13]"; out["Authorization"] != want {
		t.Fatalf("got %q, want %q", out["Authorization"], want)
	}
	out = RedactHeaders(map[string]string{"Authorization": "Basic dXNlcjpwdw=="})
	if !strings.HasPrefix(out["Authorization"], "Basic ") {
		t.Fatalf("basic scheme lost: %q", out["Authorization"])
	}
	out = RedactHeaders(map[string]string{"Authorization": "Digest q=1"})
	if !strings.HasPrefix(out["Authorization"], "Digest ") {
		t.Fatalf("digest scheme lost: %q", out["Authorization"])
	}
}

func TestRedactHeadersPassesBenignValues(t *testing.T) {
	t.Parallel()
	in := map[string]string{
		"Content-Type":  "application/json",
		"X-Request-ID":  "req-1",
		"Accept":        "text/event-stream",
		"mcp-protocol":  "2025-03-26",
		"X-Trace-Short": "eyJa", // too short to look like a JWT
	}
	out := RedactHeaders(in)
	for name, want := range in {
		if out[name] != want {
			t.Fatalf("header %q = %q, want %q", name, out[name], want)
		}
	}
}

func TestRedactHeadersRedactsBareJWTs(t *testing.T) {
	t.Parallel()
	// Any value that looks like a JWT is redacted even in a benign header.
	jwt := "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.e30.c2ln"
	out := RedactHeaders(map[string]string{"X-Custom": jwt})
	if !strings.HasPrefix(out["X-Custom"], "[REDACTED;") {
		t.Fatalf("JWT in benign header not redacted: %q", out["X-Custom"])
	}
	// But a normal long value starting with "ey J" differently is kept.
	out = RedactHeaders(map[string]string{"X-Custom": "eyKsomething-else-long-enough"})
	if out["X-Custom"] != "eyKsomething-else-long-enough" {
		t.Fatalf("benign value redacted: %q", out["X-Custom"])
	}
}

func TestRedactHeadersReturnsCopy(t *testing.T) {
	t.Parallel()
	in := map[string]string{"Authorization": "Bearer x", "X-Ok": "v"}
	out := RedactHeaders(in)
	out["X-Ok"] = "mutated"
	out["X-New"] = "added"
	if in["X-Ok"] != "v" {
		t.Fatal("input map mutated")
	}
	if len(in) != 2 {
		t.Fatalf("input map grew: %v", in)
	}
}
