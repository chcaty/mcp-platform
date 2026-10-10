// Package secretref resolves platform secret references.
//
// It is the Go half of the `readSecret` contract the Node Manager and the Node
// Gateway both implement (the removed apps/manager/src/secrets.ts and
// the removed apps/gateway/src/secrets.ts, which are the same function): `env:NAME`,
// `file:PATH`, a bare absolute path, or a plain name looked up in the
// environment and then in the mounted secrets directory.
//
// It lives in the shared module because both Go services resolve the same
// references from the same `.env` and the same mounts, and the Gateway's own
// copy had already drifted: a bare name was handed to the downstream MCP as a
// literal credential instead of being looked up, so a correctly configured
// route silently authenticated with the wrong value.
package secretref

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// simpleNamePattern is the identifier shape a plain secret name may have.
// It mirrors SIMPLE_SECRET_REF in secrets.ts, which is also the shape the
// Console accepts for a `secretRef`.
var simpleNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// DefaultDirectory is where a plain name is looked up when the environment does
// not provide it: the Kubernetes/Docker secret mount.
const DefaultDirectory = "/run/secrets"

// Read resolves one secret reference.
//
//   - `env:NAME` reads the environment variable NAME;
//   - `file:PATH` reads the file at PATH (a relative path is taken relative to
//     the working directory, as `resolve()` does in Node);
//   - a bare absolute path is shorthand for `file:`;
//   - any plain name reads NAME from the environment, then
//     `<DefaultDirectory>/NAME`.
//
// A reference that names nothing, or names something unavailable, is an error.
// It never falls back to the reference text: sending a literal like `my-secret`
// downstream as if it were a credential is worse than failing the call, because
// the failure is visible and the wrong credential is not.
//
// The error text mirrors the TypeScript message (`Secret is unavailable: …`),
// which operators and the Console already match on.
func Read(reference string) (string, error) {
	return ReadIn(reference, DefaultDirectory)
}

// ReadIn is Read with an explicit secrets directory, for a non-standard mount or
// a test.
func ReadIn(reference, directory string) (string, error) {
	secretRef := strings.TrimSpace(reference)
	var value string
	var found bool

	switch {
	case strings.HasPrefix(secretRef, "env:"):
		value, found = os.LookupEnv(secretRef[4:])
	case strings.HasPrefix(secretRef, "file:"):
		value, found = readFile(secretRef[5:])
	case filepath.IsAbs(secretRef):
		value, found = readFile(secretRef)
	case simpleNamePattern.MatchString(secretRef):
		if fromEnv, present := os.LookupEnv(secretRef); present {
			value, found = fromEnv, true
		} else {
			value, found = readFile(filepath.Join(directory, secretRef))
		}
	}

	normalized := strings.TrimSpace(value)
	if !found || normalized == "" {
		return "", fmt.Errorf("Secret is unavailable: %s", secretRef)
	}
	return normalized, nil
}

// readFile reads a secret file, reporting a read failure as "not found" so the
// caller produces the one error message the TypeScript implementation produces.
func readFile(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}
