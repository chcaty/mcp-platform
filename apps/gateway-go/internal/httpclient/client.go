// Package httpclient defines HTTP policies shared by internal Gateway clients.
package httpclient

import (
	"errors"
	"net/http"
	"strings"
)

// NewSameOrigin shares the standard connection pool and confines redirects to
// the original scheme, host and port. Internal credentials must not cross an
// authority boundary, including redirects between ports on the same hostname.
func NewSameOrigin() *http.Client {
	return &http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) == 0 || len(via) >= 10 {
			return errors.New("HTTP redirect limit exceeded")
		}
		origin := via[0].URL
		if !strings.EqualFold(next.URL.Scheme, origin.Scheme) || !strings.EqualFold(next.URL.Host, origin.Host) || next.URL.User != nil {
			return errors.New("HTTP redirect leaves the configured service origin")
		}
		return nil
	}}
}
