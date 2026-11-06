package envfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLocalEnvironmentFileParsesDotenv pins the env-file reader's contract.
//
// The manifest's `envFile` used to be read by nothing, so a local service
// configured that way started without any of the variables the operator wrote
// down — and the failure surfaced as a confusing runtime error inside the child.
func TestLocalEnvironmentFileParsesDotenv(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	path := filepath.Join(directory, ".env")
	content := strings.Join([]string{
		"# a comment",
		"",
		"PLAIN=value",
		"export EXPORTED=exported",
		`QUOTED="a b"`,
		"SINGLE='c d'",
		"EMPTY=",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	values, err := EnvFile(path)
	if err != nil {
		t.Fatalf("EnvFile: %v", err)
	}
	want := map[string]string{
		"PLAIN": "value", "EXPORTED": "exported", "QUOTED": "a b", "SINGLE": "c d", "EMPTY": "",
	}
	if len(values) != len(want) {
		t.Fatalf("values = %v, want %v", values, want)
	}
	for key, expected := range want {
		if values[key] != expected {
			t.Errorf("%s = %q, want %q", key, values[key], expected)
		}
	}

	// A missing file is empty, not an error: a service that was never given one
	// must still start.
	missing, err := EnvFile(filepath.Join(directory, "absent"))
	if err != nil || len(missing) != 0 {
		t.Fatalf("missing file = %v, %v; want empty and no error", missing, err)
	}
	// An unset path is not a file at all.
	if values, err := EnvFile(""); err != nil || values != nil {
		t.Fatalf("empty path = %v, %v", values, err)
	}

	// A malformed line and an unterminated quote are reported rather than
	// silently dropped.
	for name, body := range map[string]string{
		"no assignment":      "JUSTAWORD\n",
		"invalid name":       "1BAD=value\n",
		"unterminated quote": `BROKEN="value` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			broken := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(broken, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := EnvFile(broken); err == nil {
				t.Fatal("a malformed env file must be reported")
			}
		})
	}
}

// TestEnvFileUnquotesLikeLoadEnvFile pins the quoting and escaping rules against
// what `process.loadEnvFile` actually does, case by case and byte for byte.
//
// The previous implementation trimmed every leading and trailing quote
// character, so `FOO=""abc""` — which Node reads as the empty string — arrived as
// `abc`, and `BAR=abc"` lost a quote it never opened. Both turn into a credential
// or a setting the operator never wrote.
//
// It also did not expand escapes at all, so `A="a\nb"` reached the process as the
// four bytes `61 5c 6e 62` where Node produces `61 0a 62`. The cases below are
// Node expands `\n` inside double-quoted values.
func TestEnvFileUnquotesLikeLoadEnvFile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		line string
		want string
	}{
		{"empty double quotes", `A=""`, ""},
		{"two empty pairs", `A=""abc""`, ""},
		{"plain double quoted", `A="x y"`, "x y"},
		{"text after the closing quote", `A="a"extra`, "a"},
		{"single quoted keeps inner spaces", `A=' a '`, " a "},
		{"unquoted with a space", `A=a b`, "a b"},
		{"unquoted inline comment", `A=8080   # listen port`, "8080"},
		{"comment without separator", `A=token#comment`, "token"},
		{"quoted hash", `A="token#literal" # comment`, "token#literal"},
		{"backtick quoted hash", "A=`token#literal` # comment", "token#literal"},
		{"trailing quote on an unquoted value", `A=abc"`, `abc"`},
		{"leading quote with no pair", `A=mixed'quote`, "mixed'quote"},
		{"padded quotes", `A=  "padded"  `, "padded"},
		{"inner escaped quote is not an escape", `A="a\"b"`, `a\`},

		// Escapes, measured with process.loadEnvFile (Node v22.22.3). Node
		// expands `\n` inside double quotes and nothing else anywhere:
		//	A="a\nb"  -> 61 0a 62   (line feed)
		//	A="a\\nb" -> 61 5c 0a 62 (the second backslash pairs with the n)
		//	A='a\nb'  -> 61 5c 6e 62 (literal)
		//	A=a\nb    -> 61 5c 6e 62 (literal)
		//	A="a\rb"  -> 61 5c 72 62 (literal)
		//	A="a\tb"  -> 61 5c 74 62 (literal)
		{"double quoted escapes n", `A="a\nb"`, "a\nb"},
		{"double quoted escapes only the n", `A="a\\nb"`, "a\\\nb"},
		{"double quoted n alone", `A="\n"`, "\n"},
		{"double quoted does not escape r", `A="a\rb"`, `a\rb`},
		{"double quoted does not escape t", `A="a\tb"`, `a\tb`},
		{"double quoted does not escape u", `A="\u0041"`, `\u0041`},
		{"single quoted does not escape n", `A='a\nb'`, `a\nb`},
		{"unquoted does not escape n", `A=a\nb`, `a\nb`},
		// The expansion happens to the text between the quotes, so a value Node
		// reads as `a` is unaffected by what follows the closing quote.
		{"text after the closing quote cannot introduce an escape", `A="a"\nb`, "a"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(path, []byte(testCase.line+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			values, err := EnvFile(path)
			if err != nil {
				t.Fatalf("EnvFile(%q): %v", testCase.line, err)
			}
			got := values["A"]
			// The byte form is what the contract is about (Node is measured in
			// bytes), and it makes a `\n` that did not expand visible.
			t.Logf("EnvFile(%q) = % x, want Node's % x", testCase.line, []byte(got), []byte(testCase.want))
			if got != testCase.want {
				t.Errorf("EnvFile(%q) = %q (% x), want %q (% x)",
					testCase.line, got, []byte(got), testCase.want, []byte(testCase.want))
			}
		})
	}
}
