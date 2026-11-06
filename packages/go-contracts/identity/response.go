package identity

import (
	"encoding/json"
	"fmt"
	"io"
)

const maxIdentityResponseBytes = 4 << 20

// Both identity providers return one JSON document. Read one byte past the
// limit so a valid prefix cannot conceal an oversized or malformed response.
func decodeIdentityResponse(body io.Reader, dest any) error {
	data, err := io.ReadAll(io.LimitReader(body, maxIdentityResponseBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxIdentityResponseBytes {
		return fmt.Errorf("identity response exceeds %d bytes", maxIdentityResponseBytes)
	}
	return json.Unmarshal(data, dest)
}
