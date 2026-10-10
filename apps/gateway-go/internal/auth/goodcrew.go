package auth

import (
	"encoding/json"
	"errors"
	"strings"
)

// ErrConflictingGoodCrewTokens reports a request carrying two different GoodCrew
// tokens. The Node Gateway throws for this too, and the request is rejected
// rather than downgraded to "no token": silently ignoring the credential would
// let a caller smuggle a token past verification and be treated as anonymous.
var ErrConflictingGoodCrewTokens = errors.New("conflicting GoodCrew tokens in one MCP request")

// GoodCrewTokenFromMCPBody extracts the GoodCrew access token from an MCP
// request body. GoodCrew sends the Keycloak token in params._meta.token, which
// is where the token lives when the client cannot set an Authorization header.
//
// An unparsable body yields no token rather than an error: the MCP layer owns
// reporting a malformed request.
func GoodCrewTokenFromMCPBody(body []byte) (string, error) {
	if len(body) == 0 {
		return "", nil
	}

	// A JSON-RPC batch is an array; a single message is an object.
	var messages []json.RawMessage
	if err := json.Unmarshal(body, &messages); err != nil {
		var single json.RawMessage
		if err := json.Unmarshal(body, &single); err != nil {
			return "", nil
		}
		messages = []json.RawMessage{single}
	}

	var found string
	for _, msg := range messages {
		var envelope struct {
			Params *struct {
				Meta *struct {
					Token string `json:"token"`
				} `json:"_meta"`
			} `json:"params"`
		}
		if err := json.Unmarshal(msg, &envelope); err != nil {
			continue
		}
		if envelope.Params == nil || envelope.Params.Meta == nil {
			continue
		}
		token := strings.TrimSpace(envelope.Params.Meta.Token)
		if token == "" {
			continue
		}
		if found != "" && found != token {
			return "", ErrConflictingGoodCrewTokens
		}
		found = token
	}
	return found, nil
}
