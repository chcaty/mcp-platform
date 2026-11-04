package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sdkSession is a raw-result bridge over the SDK's public Connection API.
// HTTP, SSE framing and session IDs belong to the SDK. Only response dispatch
// lives here, since its high-level typed results discard unknown extension fields.
// This is deliberately not an Apps host or a Tasks implementation.
type sdkSession struct {
	conn     mcp.Connection
	http     *gatewayTransport
	timeout  time.Duration
	ids      atomic.Int64
	lifetime context.Context
	cancel   context.CancelFunc
	readDone chan struct{}

	mu       sync.Mutex
	pending  map[string]chan *jsonrpc.Response
	done     chan struct{}
	terminal error
	// clientFrame is copied during Connect and immutable once published.
	clientFrame map[string]json.RawMessage
}

func newSDKSession(ctx context.Context, endpoint string, client *http.Client, timeout time.Duration) (*sdkSession, error) {
	transport := &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: client,
		DisableStandaloneSSE: true, MaxEventSize: maxResponseBytes, MaxRetries: -1,
	}
	conn, err := transport.Connect(ctx)
	if err != nil {
		return nil, fmt.Errorf("mcpclient: connect transport: %w", err)
	}
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	session := &sdkSession{
		conn: conn, http: client.Transport.(*gatewayTransport), timeout: timeout,
		lifetime: lifetime, cancel: cancel, readDone: make(chan struct{}),
		pending: make(map[string]chan *jsonrpc.Response), done: make(chan struct{}),
	}
	go session.readResponses()
	return session, nil
}

func (s *sdkSession) setProtocolVersion(version string) { s.http.version.Store(version) }

func (s *sdkSession) readResponses() {
	defer close(s.readDone)
	for {
		message, err := s.conn.Read(s.lifetime)
		if err != nil {
			s.finish(err)
			return
		}
		switch message := message.(type) {
		case *jsonrpc.Response:
			s.mu.Lock()
			response := s.pending[idKey(message.ID)]
			// Dispatch each id once; repeated or unrelated frames must not block reads.
			delete(s.pending, idKey(message.ID))
			s.mu.Unlock()
			if response != nil {
				response <- message
			}
		case *jsonrpc.Request:
			if message.IsCall() {
				// No host-side sampling/elicitation/UI handlers were advertised.
				// Reject calls rather than leaving a peer waiting indefinitely.
				ctx, cancel := context.WithTimeout(s.lifetime, s.timeout)
				err := s.conn.Write(ctx, &jsonrpc.Response{
					ID: message.ID, Error: &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "client method is not supported"},
				})
				cancel()
				if err != nil {
					s.finish(err)
					return
				}
			}
			// Unsolicited notifications are ignored, matching the previous probe client.
		}
	}
}

// idKey also accepts peers that echo a numeric request id as a string.
func idKey(id jsonrpc.ID) string { return fmt.Sprint(id.Raw()) }

func (s *sdkSession) finish(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminal != nil {
		return
	}
	s.terminal = err
	close(s.done)
}

func (s *sdkSession) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("mcpclient: %s: encode request: %w", method, err)
	}
	if params == nil {
		rawParams = nil
	}
	rawParams, err = s.frameRequest(method, rawParams)
	if err != nil {
		return nil, fmt.Errorf("mcpclient: %s: %w", method, err)
	}
	id, err := jsonrpc.MakeID(float64(s.ids.Add(1)))
	if err != nil {
		return nil, err
	}
	response := make(chan *jsonrpc.Response, 1)
	key := idKey(id)
	s.mu.Lock()
	if s.terminal != nil {
		err := s.terminal
		s.mu.Unlock()
		return nil, fmt.Errorf("mcpclient: %s: %w", method, err)
	}
	s.pending[key] = response
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, key); s.mu.Unlock() }()

	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()
	ctx = withRPCMethod(ctx, method)
	// The SDK frames core method names but does not know custom Tasks task IDs.
	if strings.HasPrefix(method, "tasks/") {
		var task struct {
			ID string `json:"taskId"`
		}
		if err := json.Unmarshal(rawParams, &task); err == nil && task.ID != "" {
			ctx = context.WithValue(ctx, rpcTaskIDKey{}, task.ID)
		}
	}
	if err := s.conn.Write(ctx, &jsonrpc.Request{ID: id, Method: method, Params: rawParams}); err != nil {
		return nil, fmt.Errorf("mcpclient: %s: %w", method, err)
	}
	select {
	case reply := <-response:
		if reply.Error != nil {
			var rpcErr *jsonrpc.Error
			if errors.As(reply.Error, &rpcErr) {
				return nil, &RPCError{Code: int(rpcErr.Code), Message: rpcErr.Message, Data: rpcErr.Data}
			}
			return nil, fmt.Errorf("mcpclient: %s: %w", method, reply.Error)
		}
		return reply.Result, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("mcpclient: %s: %w", method, ctx.Err())
	case <-s.done:
		s.mu.Lock()
		err := s.terminal
		s.mu.Unlock()
		return nil, fmt.Errorf("mcpclient: %s: %w", method, err)
	}
}

func (s *sdkSession) notify(ctx context.Context, method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if params == nil {
		raw = nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()
	return s.conn.Write(withRPCMethod(ctx, method), &jsonrpc.Request{Method: method, Params: raw})
}

func (s *sdkSession) Close() error {
	s.cancel()
	s.finish(errors.New("client is closed"))
	err := s.conn.Close()
	<-s.readDone
	return err
}

// RawRequest sends standard or extension methods without typed-result filtering.
// Tasks, Apps and future extensions can keep their params and results intact.
// It does not bypass Gateway authorization or implement the extension itself.
func (c *Client) RawRequest(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if strings.TrimSpace(method) == "" {
		return nil, errors.New("mcpclient: method is required")
	}
	if method == "initialize" || method == "notifications/initialized" {
		return nil, errors.New("mcpclient: lifecycle methods are managed by Connect")
	}
	return c.roundTrip(ctx, method, params)
}

func (c *Client) roundTrip(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if c.closed.Load() {
		return nil, errors.New("mcpclient: client is closed")
	}
	return c.wire.request(ctx, method, params)
}

func (c *Client) notify(ctx context.Context, method string, params any) error {
	if c.closed.Load() {
		return errors.New("mcpclient: client is closed")
	}
	return c.wire.notify(ctx, method, params)
}
