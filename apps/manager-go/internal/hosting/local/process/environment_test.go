package process

import (
	"testing"
)

// TestReplaceRuntimeValues pins the ${PORT}/${PLUGIN_ROOT} substitution and the
// forced `--port` value.
func TestReplaceRuntimeValues(t *testing.T) {
	got := replaceRuntimeValues([]string{"python", "server.py", "--port", "0", "--root", "${PLUGIN_ROOT}"}, "/srv/app", 4321)
	want := []string{"python", "server.py", "--port", "4321", "--root", "/srv/app"}
	if !equalStrings(got, want) {
		t.Fatalf("replaceRuntimeValues() = %#v, want %#v", got, want)
	}
	got = replaceRuntimeValues([]string{"node", "index.js", "--listen=${PORT}"}, "/srv/app", 8080)
	want = []string{"node", "index.js", "--listen=8080"}
	if !equalStrings(got, want) {
		t.Fatalf("replaceRuntimeValues() = %#v, want %#v", got, want)
	}
}
