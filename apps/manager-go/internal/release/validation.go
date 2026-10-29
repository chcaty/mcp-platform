package release

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/foundation/imageref"
	"github.com/mcp-platform/manager/internal/market"
)

var (
	versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,79}$`)
	commitPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	tagPattern     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
)

// VersionID reserves one version label within its source-qualified entry.
// It is not an MCP identity and must never be used for authorization checks.
func VersionID(entryID, version string) string {
	digest := sha256.Sum256([]byte(entryID + "\x00" + version))
	return "release-" + hex.EncodeToString(digest[:16])
}

func prepareRecord(input Record, now time.Time) (Record, error) {
	record, err := cloneRecord(input)
	if err != nil {
		return Record{}, fmt.Errorf("%w: artifact snapshot cannot be copied", ErrValidation)
	}
	record.Version = strings.TrimSpace(record.Version)
	if !versionPattern.MatchString(record.Version) {
		return Record{}, fmt.Errorf("%w: version must contain 1 to 80 safe label characters", ErrValidation)
	}
	record.Notes, err = releaseText(record.Notes, "notes", 4000, true)
	if err != nil {
		return Record{}, err
	}
	metadata, err := contracts.NormalizeMCPMetadata(record.manifestMetadata())
	if err != nil {
		return Record{}, fmt.Errorf("%w: artifact metadata is invalid", ErrValidation)
	}
	record.Metadata = metadata
	if record.Manifest != nil {
		record.Manifest.Metadata = contracts.CloneMCPMetadata(metadata)
	}
	record.ID = VersionID(record.EntryID, record.Version)
	record.Status = contracts.MarketReleasePublished
	record.Revision = 1
	record.PublishedAt = timestamp(now)
	record.WithdrawnAt = ""
	record.WithdrawReason = ""
	if record.SourceRevision == "" && record.Manifest != nil {
		record.SourceRevision = record.Manifest.SourceRevision
	}
	if err := validateStored(record.ID, record); err != nil {
		return Record{}, err
	}
	return record, nil
}

func (record Record) manifestMetadata() *contracts.MCPMetadata {
	if record.Manifest == nil {
		return nil
	}
	return record.Manifest.Metadata
}

func validateStored(id string, record Record) error {
	bad := func(reason string) error { return fmt.Errorf("%w: %s", ErrValidation, reason) }
	if record.ID != id || id != VersionID(record.EntryID, record.Version) || !versionPattern.MatchString(record.Version) {
		return bad("release identity does not match source and version")
	}
	if record.RepoID == "" || record.McpID == "" || record.EntryID != market.Key("repository", record.RepoID, record.McpID) {
		return bad("release source identity is invalid")
	}
	if record.Manifest == nil || record.Manifest.RepoID != record.RepoID || record.Manifest.ID != record.McpID || record.Manifest.Commit != record.Commit || record.Manifest.ImageRepository != record.ImageRepository || record.Manifest.SourceRevision != record.SourceRevision {
		return bad("artifact manifest does not match the frozen source")
	}
	if !commitPattern.MatchString(record.Commit) || !imageref.ValidDigest(record.Digest) {
		return bad("a fixed commit and image digest are required")
	}
	if record.ImageRepository == "" || strings.ContainsAny(record.ImageRepository, " \t\r\n@") || strings.Contains(record.ImageRepository, "://") || !tagPattern.MatchString(record.Tag) {
		return bad("image repository or tag is invalid")
	}
	if record.BuildID == "" || record.DeploymentID == "" {
		return bad("build and verified deployment evidence are required")
	}
	if _, err := releaseText(record.Notes, "notes", 4000, true); err != nil {
		return err
	}
	metadata, err := contracts.NormalizeMCPMetadata(record.Manifest.Metadata)
	if err != nil || !reflect.DeepEqual(metadata, record.Metadata) {
		return bad("release metadata does not match the artifact snapshot")
	}
	if _, err := time.Parse(time.RFC3339Nano, record.PublishedAt); err != nil {
		return bad("publishedAt is invalid")
	}
	switch record.Status {
	case contracts.MarketReleasePublished:
		if record.Revision != 1 || record.WithdrawnAt != "" || record.WithdrawReason != "" {
			return bad("published release has inconsistent lifecycle evidence")
		}
	case contracts.MarketReleaseWithdrawn:
		if record.Revision != 2 || strings.TrimSpace(record.WithdrawReason) == "" {
			return bad("withdrawn release has inconsistent lifecycle evidence")
		}
		if _, err := time.Parse(time.RFC3339Nano, record.WithdrawnAt); err != nil {
			return bad("withdrawnAt is invalid")
		}
		if _, err := releaseText(record.WithdrawReason, "withdrawReason", 1000, true); err != nil {
			return err
		}
	default:
		return bad("release status is invalid")
	}
	return validateQuality(record.Quality)
}

func validateQuality(quality contracts.MarketReleaseQuality) error {
	bad := func(reason string) error { return fmt.Errorf("%w: %s", ErrValidation, reason) }
	if quality.Status != contracts.MarketQualityPassed && quality.Status != contracts.MarketQualityWarning {
		return bad("release quality must pass before publication")
	}
	if _, err := time.Parse(time.RFC3339Nano, quality.CheckedAt); err != nil {
		return bad("quality check timestamp is invalid")
	}
	if quality.Kind != "" && quality.Kind != "native-read-only" {
		return bad("quality check kind is unsupported")
	}
	if _, err := releaseText(quality.Coverage, "quality.coverage", 1000, true); err != nil {
		return err
	}
	if len(quality.Checks) == 0 || len(quality.Checks) > 256 {
		return bad("quality evidence requires 1 to 256 checks")
	}
	passed := false
	for _, check := range quality.Checks {
		if check.ID == "" || check.Label == "" {
			return bad("quality check identifiers and labels are required")
		}
		for _, field := range []struct {
			name, value string
			maximum     int
		}{{"quality.check.id", check.ID, 160}, {"quality.check.label", check.Label, 240}, {"quality.check.serverId", check.ServerID, 160}} {
			if _, err := releaseText(field.value, field.name, field.maximum, false); err != nil {
				return err
			}
		}
		switch check.Status {
		case contracts.MarketReleaseCheckPass:
			passed = true
		case contracts.MarketReleaseCheckWarning:
			if quality.Status != contracts.MarketQualityWarning {
				return bad("quality warnings must remain visible")
			}
		case contracts.MarketReleaseCheckInfo:
		default:
			return bad("quality checks contain a failure or unsupported status")
		}
	}
	if !passed {
		return bad("quality evidence must include a successful check")
	}
	return nil
}

func releaseText(value, name string, maximum int, multiline bool) (string, error) {
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("%w: %s must contain valid UTF-8", ErrValidation, name)
	}
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) > maximum || strings.ContainsFunc(value, func(character rune) bool {
		return unicode.IsControl(character) && (!multiline || (character != '\n' && character != '\r' && character != '\t'))
	}) {
		return "", fmt.Errorf("%w: %s contains unsupported characters or is too long", ErrValidation, name)
	}
	return value, nil
}
