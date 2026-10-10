// Package envfile parses dotenv files.
//
// It lives in the shared module because *both* services load `<PLATFORM_ROOT>
// /.env` at startup, exactly like the two Node entry points call
// `process.loadEnvFile`: the Manager for its own configuration, the Gateway for
// its control address, tokens and Keycloak coordinates. Duplicating the parser
// would let the two drift on what they accept, and a deployment's single .env is
// read by both.
package envfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

// envFileNamePattern is the identifier shape a dotenv key must have, matching
// the parser Node's `loadEnvFile` and the local supervisor both use.
var envFileNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// EnvFile parses a dotenv file. A missing file is empty, not an error;
// anything else is reported to the caller.
//
// The parser accepts `export `, comments and blank lines, and requires an
// identifier on the left of `=`, so a typo fails loudly instead of being read as
// a variable nobody can explain. It is the same shape Node's `loadEnvFile`
// accepts, which is what parses the platform's own `<root>/.env`.
func EnvFile(path string) (map[string]string, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	values := make(map[string]string)
	for index, originalLine := range strings.Split(strings.ReplaceAll(string(content), "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(originalLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		assignment := line
		if strings.HasPrefix(assignment, "export ") {
			assignment = strings.TrimSpace(strings.TrimPrefix(assignment, "export "))
		}
		separator := strings.Index(assignment, "=")
		if separator <= 0 {
			return nil, fmt.Errorf("%s:%d: invalid environment assignment", path, index+1)
		}
		key := strings.TrimSpace(assignment[:separator])
		if !envFileNamePattern.MatchString(key) {
			return nil, fmt.Errorf("%s:%d: invalid environment assignment", path, index+1)
		}
		value, err := unquoteEnvironmentValue(strings.TrimSpace(assignment[separator+1:]))
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, index+1, err)
		}
		values[key] = value
	}
	return values, nil
}

// errUnterminatedQuote reports a value that opens a quote and never closes it.
var errUnterminatedQuote = errors.New("unterminated quoted environment value")

// unquoteEnvironmentValue strips one quote pair and expands the one escape
// `process.loadEnvFile` expands, exactly as Node does it.
//
// Node takes the text between the first quote and the next quote of the same
// kind and ignores whatever follows it (`"a"extra` is `a`, `""abc""` is the empty
// string), and leaves a value that does not start with a quote untouched
// (`abc"` stays `abc"`). Trimming every quote character — which
// `strings.Trim(value, "\"'")` did — turned `""abc""` into `abc`, so a value
// Node read as empty arrived as a secret the operator never wrote.
//
// Inside a DOUBLE-quoted value Node then replaces every occurrence of the
// two-character sequence `\n` with a line feed, and does nothing else: not `\r`,
// not `\t`, not `\\`, not `\uXXXX`, and nothing at all in a single-quoted or
// unquoted value. Measured with `process.loadEnvFile` on Node v22.22.3, in bytes:
//
//	input              Node value        Node bytes        before this fix
//	A="a\nb"           a<LF>b            61 0a 62          61 5c 6e 62
//	A="a\\nb"          a\<LF>b           61 5c 0a 62       61 5c 5c 6e 62
//	A='a\nb'           a\nb              61 5c 6e 62       61 5c 6e 62
//	A=a\nb             a\nb              61 5c 6e 62       61 5c 6e 62
//	A="a\rb"           a\rb              61 5c 72 62       61 5c 72 62
//	A="a\tb"           a\tb              61 5c 74 62       61 5c 74 62
//	A="\n"             <LF>              0a                5c 6e
//
// The `\\nb` row is what pins the rule to a left-to-right replacement of the
// literal pair: the first backslash is left alone and the second pairs with the
// `n`, where decoding `\\` first would have produced `a\nb` (61 5c 6e 62).
// strings.ReplaceAll performs exactly that non-overlapping left-to-right pass.
//
// Registered divergence (docs/archive/go-rewrite-roadmap.md §7): when the quote is never
// closed, Node never errors — it reads on until a matching quote or the end of
// the file and keeps the whole text as the value (so one stray quote folds the
// following lines into a variable), whereas this parser reports the malformed
// line. Refusing to start on a configuration the operator clearly did not mean is
// the safer half of that difference.
func unquoteEnvironmentValue(value string) (string, error) {
	if value == "" {
		return value, nil
	}
	quote := value[0]
	if quote != '"' && quote != '\'' {
		return value, nil
	}
	end := strings.IndexByte(value[1:], quote)
	if end < 0 {
		return "", errUnterminatedQuote
	}
	unquoted := value[1 : 1+end]
	if quote == '"' {
		// Only a double-quoted value is escaped, and only `\n` is an escape.
		unquoted = strings.ReplaceAll(unquoted, `\n`, "\n")
	}
	return unquoted, nil
}

// LoadEnvFile reads path and sets every variable it declares that is not already
// set in the environment.
//
// It mirrors `process.loadEnvFile`, which both Node entry points call on
// `<PLATFORM_ROOT>/.env` before they read any other variable:
//
//   - an existing variable wins, so an operator's explicit environment is never
//     silently replaced by a file;
//   - a missing file is not an error, because most deployments have none;
//   - a malformed file *is* an error: Node re-throws anything that is not ENOENT,
//     and starting with a half-read configuration is worse than not starting.
func LoadEnvFile(path string) error {
	values, err := EnvFile(path)
	if err != nil {
		return fmt.Errorf("loading %s: %w", path, err)
	}
	for key, value := range values {
		if _, present := os.LookupEnv(key); present {
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("setting %s from %s: %w", key, path, err)
		}
	}
	return nil
}
