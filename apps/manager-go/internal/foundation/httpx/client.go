package httpx

import "net/http"

// WithoutRedirects copies a client while retaining its transport, timeout and
// cookie jar. Internal requests carrying control credentials must only reach
// their configured endpoint, even when a same-host redirect changes the port.
// The supplied client (or http.DefaultClient) is never modified.
func WithoutRedirects(client *http.Client) *http.Client {
	if client == nil {
		client = http.DefaultClient
	}
	copy := *client
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}
