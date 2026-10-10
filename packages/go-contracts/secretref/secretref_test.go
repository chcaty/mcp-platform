package secretref_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts/secretref"
)

// TestReadResolvesEveryReferenceForm pins the four forms the TypeScript
// `readSecret` accepts, against one implementation both Go services use.
func TestReadResolvesEveryReferenceForm(t *testing.T) {
	// No t.Parallel: t.Setenv forbids it.
	t.Setenv("SECRETREF_FROM_ENV", "  from-env  ")

	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "mounted-name"), []byte("from-mount\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(directory, "file-name")
	if err := os.WriteFile(filePath, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, testCase := range []struct {
		name      string
		reference string
		want      string
	}{
		{name: "env: is trimmed", reference: "env:SECRETREF_FROM_ENV", want: "from-env"},
		{name: "file: content is trimmed", reference: "file:" + filePath, want: "from-file"},
		{name: "a bare absolute path is file:", reference: filePath, want: "from-file"},
		{name: "a plain name reads the environment", reference: "SECRETREF_FROM_ENV", want: "from-env"},
		{name: "a plain name falls back to the secrets directory", reference: "mounted-name", want: "from-mount"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := secretref.ReadIn(testCase.reference, directory)
			if err != nil {
				t.Fatalf("ReadIn(%q): %v", testCase.reference, err)
			}
			if got != testCase.want {
				t.Fatalf("ReadIn(%q) = %q, want %q", testCase.reference, got, testCase.want)
			}
		})
	}
}

// TestReadRefusesWhatItCannotResolve pins the fail-closed rule that the Gateway
// used to break: an unresolvable reference is an error, never the reference text
// itself. Handing `my-secret` downstream as a credential is a wrong credential
// sent silently, which is exactly what an operator cannot see.
func TestReadRefusesWhatItCannotResolve(t *testing.T) {
	directory := t.TempDir()

	for _, testCase := range []struct{ name, reference string }{
		{name: "unset env:", reference: "env:SECRETREF_ABSENT"},
		{name: "missing file:", reference: "file:" + filepath.Join(directory, "absent")},
		{name: "missing absolute path", reference: filepath.Join(directory, "absent")},
		{name: "plain name that names nothing", reference: "absent-name"},
		{name: "empty reference", reference: "   "},
		// `secret:` is a header-value prefix in downstream-auth.ts, not a
		// reference form: readSecret rejects it, and so must this.
		{name: "secret: is not a reference form", reference: "secret:literal"},
		{name: "a name with a colon is not a plain name", reference: "a:b"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := secretref.ReadIn(testCase.reference, directory)
			if err == nil {
				t.Fatalf("ReadIn(%q) = %q, want an error", testCase.reference, got)
			}
			if !strings.Contains(err.Error(), "Secret is unavailable") {
				t.Fatalf("error = %v, want the TypeScript message", err)
			}
			if got != "" {
				t.Fatalf("ReadIn(%q) returned %q together with an error", testCase.reference, got)
			}
		})
	}
}

// TestReadRefusesAnEmptySecret: a file that exists but holds nothing is not a
// credential, and TypeScript trims before deciding (secrets.ts `!normalized`).
func TestReadRefusesAnEmptySecret(t *testing.T) {
	t.Setenv("SECRETREF_BLANK", "   ")

	directory := t.TempDir()
	blank := filepath.Join(directory, "blank")
	if err := os.WriteFile(blank, []byte("\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, reference := range []string{"env:SECRETREF_BLANK", "file:" + blank, "SECRETREF_BLANK"} {
		if got, err := secretref.ReadIn(reference, directory); err == nil {
			t.Fatalf("ReadIn(%q) = %q, want an error for a blank secret", reference, got)
		}
	}
}
