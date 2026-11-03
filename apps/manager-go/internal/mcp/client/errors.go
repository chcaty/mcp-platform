package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTPError reports a non-2xx HTTP response from the Gateway. The error string
// always contains the numeric status code, so callers can recognise an
// authentication failure (401/403) without parsing the body.
type HTTPError struct {
	// Method is the JSON-RPC method that was being sent.
	Method string
	// StatusCode is the HTTP status code.
	StatusCode int
	// Status is the raw HTTP status line, e.g. "401 Unauthorized".
	Status string
	// Body is a short excerpt of the response body.
	Body string
	// RPC is a matching JSON-RPC error carried by an HTTP 400/404 response.
	// StatusCode and the short Body remain available to HTTP-aware callers.
	RPC *RPCError
}

// Unwrap exposes structured MCP errors without discarding their HTTP status.
func (e *HTTPError) Unwrap() error {
	if e.RPC != nil {
		return e.RPC
	}
	return nil
}

// Error implements the error interface.
func (e *HTTPError) Error() string {
	var b strings.Builder
	b.WriteString("mcpclient: ")
	if e.Method != "" {
		b.WriteString(e.Method)
		b.WriteString(": ")
	}
	fmt.Fprintf(&b, "HTTP %d", e.StatusCode)
	text := statusText(e.Status)
	if text == "" {
		text = http.StatusText(e.StatusCode)
	}
	if text != "" {
		b.WriteString(" ")
		b.WriteString(text)
	}
	if e.Body != "" {
		b.WriteString(": ")
		b.WriteString(e.Body)
	}
	return b.String()
}

// RPCError is a JSON-RPC error object returned by the server. Its message always
// contains the numeric JSON-RPC code.
type RPCError struct {
	// Code is the JSON-RPC error code.
	Code int
	// Message is the JSON-RPC error message.
	Message string
	// Data is the optional JSON-RPC error data, verbatim.
	Data json.RawMessage
}

// Error implements the error interface.
func (e *RPCError) Error() string {
	if len(e.Data) > 0 && !bytes.Equal(bytes.TrimSpace(e.Data), []byte("null")) {
		return fmt.Sprintf("mcpclient: JSON-RPC error %d: %s: %s", e.Code, e.Message, e.Data)
	}
	return fmt.Sprintf("mcpclient: JSON-RPC error %d: %s", e.Code, e.Message)
}

// --- helpers ---

// readSnippet reads a short, trimmed excerpt of an error response body.
func readSnippet(r io.Reader) string {
	data, _ := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	return strings.TrimSpace(string(data))
}

// statusText turns an HTTP status line such as "401 Unauthorized" into
// "Unauthorized", and a bare code such as "401" into "".
func statusText(status string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return ""
	}
	if idx := strings.IndexByte(status, ' '); idx >= 0 {
		return strings.TrimSpace(status[idx+1:])
	}
	if _, err := strconv.Atoi(status); err == nil {
		return ""
	}
	return status
}

// defaultTransport builds the HTTP transport used when Options.HTTPClient is
// not supplied. Requests are bounded by context, not by a client timeout, so
// that SSE streams can be read frame by frame.
func defaultTransport() http.RoundTripper {
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}
