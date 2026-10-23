package buildkitexec

import (
	"fmt"
	"regexp"
	"strings"
)

var pipInstallInstruction = regexp.MustCompile(`(?i)\b(?:pip3?|python3?\s+-m\s+pip)\s+install\b`)
var pipIndexArgInstruction = regexp.MustCompile(`(?i)^ARG\s+PIP_INDEX_URL(?:\s|=|$)`)

// checkPipIndexArg ensures a Dockerfile stage can actually consume the
// configured build argument before installing Python dependencies.
func checkPipIndexArg(dockerfile string) error {
	joined := strings.ReplaceAll(strings.ReplaceAll(dockerfile, "\\\r\n", " "), "\\\n", " ")
	declared := false
	for _, raw := range strings.Split(joined, "\n") {
		instruction := strings.TrimSpace(raw)
		if instruction == "" || strings.HasPrefix(instruction, "#") {
			continue
		}
		upper := strings.ToUpper(instruction)
		switch {
		case strings.HasPrefix(upper, "FROM "):
			declared = false
		case pipIndexArgInstruction.MatchString(instruction):
			declared = true
		case strings.HasPrefix(upper, "RUN ") && pipInstallInstruction.MatchString(instruction) && !declared:
			return fmt.Errorf("Dockerfile runs pip install without ARG PIP_INDEX_URL in that stage; declare the ARG before RUN so the selected PyPI source takes effect")
		}
	}
	return nil
}
