package release

import (
	"fmt"
	"strings"
)

// ValidatePublicationInput checks editable labels before any runtime probes.
// Artifact evidence is validated separately when the version is persisted.
func ValidatePublicationInput(version, notes string) error {
	_, _, err := normalizePublicationInput(version, notes)
	return err
}

func normalizePublicationInput(version, notes string) (string, string, error) {
	version = strings.TrimSpace(version)
	if !versionPattern.MatchString(version) {
		return "", "", fmt.Errorf("%w: version must contain 1 to 80 safe label characters", ErrValidation)
	}
	notes, err := releaseText(notes, "notes", 4000, true)
	if err != nil {
		return "", "", err
	}
	return version, notes, nil
}
