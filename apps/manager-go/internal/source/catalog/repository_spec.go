package catalog

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/mcp-platform/contracts"
)

var (
	gitSchemePattern  = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
	scpLikeGitPattern = regexp.MustCompile(`^[^@\s]+@[^:\s]+:.+$`)
)

// RepositorySpecError identifies the invalid field instead of collapsing all
// input failures into one generic message.
type RepositorySpecError struct {
	Field  string
	Reason string
}

func (e *RepositorySpecError) Error() string {
	return fmt.Sprintf("invalid repository %s: %s", e.Field, e.Reason)
}

// selectedMCPs is the validated value object used by both sparse checkout and
// scan filtering. It names *top-level directories* of the repository; a disabled
// selection means every directory is included.
//
// The manifest never takes part in the decision. A directory is pulled and
// scanned because the operator named it, not because of the `id` the mcp.yaml
// inside it happens to declare — the two are routinely different (a
// `weather-mcp/` directory holding `id: weather`), and requiring them to agree
// made the selection unusable on exactly the monorepos it exists for.
type selectedMCPs struct {
	enabled bool
	ids     []string
	set     map[string]struct{}
}

// selectionDirectoryPattern is the shape of one top-level directory name.
//
// Deliberately not the MCP id pattern: the selection names directories, so a
// name the manifest grammar would reject (dots, non-ASCII) is still a legitimate
// filter. What it does reject is anything that is not a single path segment —
// the value is joined onto the checkout and compared against tree entries, so a
// separator or a `..` would escape the checkout or match the wrong subtree.
var selectionDirectoryPattern = regexp.MustCompile(`^[^/\\]+$`)

func validateSelectionDirectory(name string) string {
	if name == "" {
		return "must not be empty"
	}
	if !selectionDirectoryPattern.MatchString(name) {
		return "must be a single top-level directory name, without a path separator"
	}
	if name == "." || name == ".." {
		return fmt.Sprintf("%q is not a directory name", name)
	}
	return ""
}

func parseSelectedMCPs(input *contracts.MCPSelection) (selectedMCPs, error) {
	if input == nil {
		return selectedMCPs{}, nil
	}
	if len(input.MCPIDs) == 0 {
		return selectedMCPs{}, &RepositorySpecError{
			Field:  "mcpSelection.mcpIds",
			Reason: "must contain at least one directory name",
		}
	}

	selection := selectedMCPs{
		enabled: true,
		ids:     make([]string, 0, len(input.MCPIDs)),
		set:     make(map[string]struct{}, len(input.MCPIDs)),
	}
	for _, rawID := range input.MCPIDs {
		id := strings.TrimSpace(rawID)
		if id != rawID {
			return selectedMCPs{}, &RepositorySpecError{
				Field:  "mcpSelection.mcpIds",
				Reason: fmt.Sprintf("%q must not have surrounding whitespace", rawID),
			}
		}
		if reason := validateSelectionDirectory(id); reason != "" {
			return selectedMCPs{}, &RepositorySpecError{
				Field:  "mcpSelection.mcpIds",
				Reason: fmt.Sprintf("%q %s", rawID, reason),
			}
		}
		if _, duplicate := selection.set[id]; duplicate {
			return selectedMCPs{}, &RepositorySpecError{
				Field:  "mcpSelection.mcpIds",
				Reason: fmt.Sprintf("contains duplicate directory %q", id),
			}
		}
		selection.ids = append(selection.ids, id)
		selection.set[id] = struct{}{}
	}
	sort.Strings(selection.ids)
	return selection, nil
}

func (s selectedMCPs) Enabled() bool { return s.enabled }

// IncludesSubdir reports whether a scanned MCP belongs to the selection.
//
// The selection names top-level directories and nothing else. The comparison is
// exact on the first path segment, so selecting `foo` pulls in everything the
// cone materialized under `foo` — including a manifest nested at `foo/bar` —
// while never matching a sibling called `foobar`. A root-level manifest has no
// top-level directory to match and is therefore outside an active selection.
func (s selectedMCPs) IncludesSubdir(subdir string) bool {
	if !s.enabled {
		return true
	}
	top, _, _ := strings.Cut(subdir, "/")
	if top == "" {
		return false
	}
	_, ok := s.set[top]
	return ok
}

// IDs returns an owned copy of the selected directory names.
//
// make+copy rather than append([]string(nil), ...): an enabled-but-empty
// selection still serializes its MCPSelection, and appending zero elements onto
// a nil slice returns nil, which encodes as `mcpIds: null`. The Console reads
// `spec.mcpSelection?.mcpIds.length`, which throws on null.
func (s selectedMCPs) IDs() []string {
	out := make([]string, len(s.ids))
	copy(out, s.ids)
	return out
}

// normalizeRepositorySpec validates user input and returns an owned,
// deterministic copy suitable for persistence.
func (s *Service) normalizeRepositorySpec(spec contracts.RepositorySpec) (contracts.RepositorySpec, selectedMCPs, error) {
	invalid := func(field, reason string) (contracts.RepositorySpec, selectedMCPs, error) {
		return contracts.RepositorySpec{}, selectedMCPs{}, &RepositorySpecError{Field: field, Reason: reason}
	}
	if !s.idPattern.MatchString(spec.ID) {
		return invalid("id", "must match "+s.idPattern.String())
	}
	if !validGitURL(spec.URL) {
		return invalid("url", "must be a supported Git URL or local path")
	}
	if spec.Auth != contracts.RepositoryAuthHTTPSToken && spec.Auth != contracts.RepositoryAuthSSHKey {
		return invalid("auth", "must be https-token or ssh-key")
	}
	if strings.TrimSpace(spec.Ref) == "" {
		return invalid("ref", "must not be empty")
	}
	if spec.Content != "" && spec.Content != "mcp" && spec.Content != "skill" && spec.Content != "both" {
		return invalid("content", "must be mcp, skill or both")
	}
	if spec.Content == "skill" && spec.MCPSelection != nil {
		return invalid("mcpSelection", "requires MCP discovery")
	}
	selection, err := parseSelectedMCPs(spec.MCPSelection)
	if err != nil {
		return contracts.RepositorySpec{}, selectedMCPs{}, err
	}
	if selection.Enabled() {
		spec.MCPSelection = &contracts.MCPSelection{MCPIDs: selection.IDs()}
	} else {
		spec.MCPSelection = nil
	}
	return spec, selection, nil
}

// validGitURL validates a user-supplied git remote URL enough to pass it to
// git safely.
func validGitURL(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || strings.HasPrefix(trimmed, "-") {
		return false
	}
	if strings.ContainsFunc(trimmed, unicode.IsSpace) {
		return false
	}
	if gitSchemePattern.MatchString(trimmed) {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return false
		}
		switch parsed.Scheme {
		case "http", "https", "ssh", "git", "file":
			return true
		default:
			return false
		}
	}
	if scpLikeGitPattern.MatchString(trimmed) {
		return true
	}
	return strings.HasPrefix(trimmed, ".") || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "~")
}
