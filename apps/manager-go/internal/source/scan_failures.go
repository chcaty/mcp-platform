package source

import "errors"

// Blocking findings are separate from public scan warnings so a caller never
// has to parse diagnostic text to distinguish a broken MCP from a grouping dir.
type scanFailure struct {
	err               error
	coversDescendants bool
}

func (s *checkoutScanner) blockingIssue(subdir, message string, coversDescendants bool) {
	s.issues = append(s.issues, ScanIssue{Path: subdir, Message: message})
	s.recordFailure(subdir, message, coversDescendants)
}

func (s *checkoutScanner) recordFailure(subdir, message string, coversDescendants bool) {
	failure := s.failures[subdir]
	failure.err = errors.Join(failure.err, errors.New(message))
	failure.coversDescendants = failure.coversDescendants || coversDescendants
	s.failures[subdir] = failure
}

func (s *checkoutScanner) conflictingID(subdir, id, message string) {
	if previous, exists := s.idDirectories[id]; exists {
		s.recordFailure(previous, message, true)
	}
	s.blockingIssue(subdir, message, true)
}
