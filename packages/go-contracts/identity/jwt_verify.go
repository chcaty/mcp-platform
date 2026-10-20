package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// VerifyJWT verifies a compact JWS and returns its claims. It supports RS256,
// PS256 and ES256, and checks the issuer and audience when they are configured.
//
// The signature is checked against the keys the JWKS client holds, then the
// registered claims are validated: exp must be in the future, nbf must not be,
// and sub and iss must be present. Token contents are never logged.
func VerifyJWT(ctx context.Context, token string, client *JWKSClient, expectedIssuer string, expectedAudience string) (map[string]any, error) {
	header, claims, signingInput, signature, err := parseCompactJWS(token)
	if err != nil {
		return nil, err
	}

	alg, _ := header["alg"].(string)
	alg = strings.TrimSpace(alg)
	if alg == "" || strings.EqualFold(alg, "none") || !jwsAlgorithms[alg] {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedAlgorithm, alg)
	}
	if len(signature) == 0 {
		return nil, fmt.Errorf("%w: empty signature", ErrTokenMalformed)
	}
	if client == nil {
		return nil, fmt.Errorf("%w: no JWKS client configured", ErrUnknownKey)
	}

	kid, _ := header["kid"].(string)
	key, err := client.verifyKeys(ctx, kid, alg)
	if err != nil {
		return nil, err
	}
	if err := verifySignature(alg, key, signingInput, signature); err != nil {
		return nil, err
	}
	if err := validateClaims(claims, expectedIssuer, expectedAudience, time.Now()); err != nil {
		return nil, err
	}
	return claims, nil
}

// DecodeJWTUnverified parses a compact JWS without verifying the signature.
// Used only for diagnostics.
func DecodeJWTUnverified(token string) (header map[string]any, claims map[string]any, err error) {
	header, claims, _, _, err = parseCompactJWS(token)
	if err != nil {
		return nil, nil, err
	}
	return header, claims, nil
}

// parseCompactJWS splits and decodes a compact JWS. The signature may be empty:
// an unsecured ("alg":"none") token is rejected later, with a clearer error.
func parseCompactJWS(token string) (header map[string]any, claims map[string]any, signingInput string, signature []byte, err error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil, nil, "", nil, fmt.Errorf("%w: expected 3 segments, got %d", ErrTokenMalformed, len(parts))
	}
	headerBytes, err := decodeSegment(parts[0])
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: header is not base64url", ErrTokenMalformed)
	}
	claimsBytes, err := decodeSegment(parts[1])
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: payload is not base64url", ErrTokenMalformed)
	}
	signature, err = decodeSegment(parts[2])
	if err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: signature is not base64url", ErrTokenMalformed)
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: header is not JSON", ErrTokenMalformed)
	}
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		return nil, nil, "", nil, fmt.Errorf("%w: payload is not JSON", ErrTokenMalformed)
	}
	return header, claims, parts[0] + "." + parts[1], signature, nil
}

// decodeSegment decodes one base64url JWS segment, tolerating padding.
func decodeSegment(segment string) ([]byte, error) {
	trimmed := strings.TrimRight(segment, "=")
	if trimmed == "" {
		return nil, nil
	}
	return base64.RawURLEncoding.DecodeString(trimmed)
}

// selectKeys returns every JWKS key a token could have been signed with. An
// empty kid accepts every key compatible with the algorithm; an explicit kid
// must match.
//
// It returns a list rather than one key so the caller can tell "exactly one"
// from "more than one": jose's createLocalJWKSet refuses an ambiguous set, so
// verifyKeys rejects the token instead of trying each candidate. Picking the
// first would verify against an arbitrary key; trying all of them would accept
// a token signed by any key the document holds for that algorithm.
func selectKeys(keys []JWK, kid, alg string) []JWK {
	var candidates []JWK
	for _, key := range keys {
		if !keySupportsAlgorithm(key, alg) {
			continue
		}
		if kid != "" && key.Kid != kid {
			continue
		}
		candidates = append(candidates, key)
	}
	return candidates
}

// keySupportsAlgorithm reports whether a JWK can verify a signature of alg.
//
// The first three tests are jose's isUsableJWK, which is the whole eligibility
// contract the TypeScript verifier had: `use === undefined || use === "sig"`, an
// `alg` that either is absent or names this algorithm, and the key_ops/ext rules
// below. A key that fails any of them is not a candidate at all, so it can
// neither verify a signature nor make an otherwise unambiguous key set look
// ambiguous.
func keySupportsAlgorithm(key JWK, alg string) bool {
	// jose's isUsableJWK: `use === undefined || use === "sig"`. A key published
	// for encryption must never verify a signature.
	if key.Use != "" && key.Use != "sig" {
		return false
	}
	if !keyOpsAllowVerify(key.KeyOps) {
		return false
	}
	if !extIsAbsentOrBoolean(key.Ext) {
		return false
	}
	if key.Alg != "" && key.Alg != alg {
		return false
	}
	switch alg {
	case "RS256", "PS256":
		return key.Kty == "RSA" && key.N != "" && key.E != ""
	case "ES256":
		if key.Kty != "EC" {
			return false
		}
		if key.Crv != "" && !strings.EqualFold(key.Crv, "P-256") {
			return false
		}
		return key.X != "" && key.Y != ""
	}
	return false
}

// keyOpsAllowVerify mirrors jose's key_ops rule: the member must be absent, or
// an array of UNIQUE strings that contains "verify".
//
// A present member of any other shape is not usable — including `null`, which is
// not an array (json.Unmarshal into a slice would otherwise accept it silently)
// — and a duplicate operation is refused exactly as `keyOps.indexOf(operation)
// === index` refuses it. The key is then skipped, not the document: see the JWK
// comment.
func keyOpsAllowVerify(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return false
	}
	operations, ok := decoded.([]any)
	if !ok {
		return false
	}
	seen := make(map[string]bool, len(operations))
	hasVerify := false
	for _, item := range operations {
		operation, ok := item.(string)
		if !ok || seen[operation] {
			return false
		}
		seen[operation] = true
		if operation == "verify" {
			hasVerify = true
		}
	}
	return hasVerify
}

// extIsAbsentOrBoolean mirrors jose's `ext === undefined || typeof ext ==
// "boolean"`: any other JSON type makes the key unusable.
func extIsAbsentOrBoolean(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return false
	}
	_, ok := decoded.(bool)
	return ok
}

// verifySignature checks a JWS signature with the key the token names.
func verifySignature(alg string, key JWK, signingInput string, signature []byte) error {
	digest := sha256.Sum256([]byte(signingInput))

	switch alg {
	case "RS256", "PS256":
		publicKey, err := key.rsaPublicKey()
		if err != nil {
			return err
		}
		if alg == "PS256" {
			// RFC 7518 fixes the PSS salt length at the digest size, which
			// rsa.PSSSaltLengthEqualsHash expresses.
			options := &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}
			if err := rsa.VerifyPSS(publicKey, crypto.SHA256, digest[:], signature, options); err != nil {
				return fmt.Errorf("%w: %s", ErrInvalidSignature, alg)
			}
			return nil
		}
		if err := rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidSignature, alg)
		}
		return nil

	case "ES256":
		publicKey, err := key.ecdsaPublicKey()
		if err != nil {
			return err
		}
		keySize := (publicKey.Curve.Params().BitSize + 7) / 8
		if len(signature) != 2*keySize {
			return fmt.Errorf("%w: %s signature must be %d bytes", ErrInvalidSignature, alg, 2*keySize)
		}
		r := new(big.Int).SetBytes(signature[:keySize])
		s := new(big.Int).SetBytes(signature[keySize:])
		if !ecdsa.Verify(publicKey, digest[:], r, s) {
			return fmt.Errorf("%w: %s", ErrInvalidSignature, alg)
		}
		return nil
	}

	return fmt.Errorf("%w: %q", ErrUnsupportedAlgorithm, alg)
}

// rsaPublicKey decodes the RSA public key of a JWK.
func (k JWK) rsaPublicKey() (*rsa.PublicKey, error) {
	modulus, err := decodeBigInt(k.N)
	if err != nil {
		return nil, fmt.Errorf("%w: RSA modulus is not base64url", ErrTokenMalformed)
	}
	exponent, err := decodeBigInt(k.E)
	if err != nil {
		return nil, fmt.Errorf("%w: RSA exponent is not base64url", ErrTokenMalformed)
	}
	if modulus.Sign() <= 0 || exponent.Sign() <= 0 || exponent.BitLen() > 31 {
		return nil, fmt.Errorf("%w: RSA key parameters are invalid", ErrTokenMalformed)
	}
	if modulus.BitLen() < minRSAKeyBits {
		return nil, fmt.Errorf("%w: RSA modulus is %d bits, want at least %d", ErrInvalidSignature, modulus.BitLen(), minRSAKeyBits)
	}
	return &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}, nil
}

// ecdsaPublicKey decodes the EC public key of a JWK. Only P-256 can occur: it
// is the only curve ES256 names.
func (k JWK) ecdsaPublicKey() (*ecdsa.PublicKey, error) {
	if k.Crv != "" && !strings.EqualFold(k.Crv, "P-256") {
		return nil, fmt.Errorf("%w: curve %q does not match ES256", ErrTokenMalformed, k.Crv)
	}
	x, err := decodeBigInt(k.X)
	if err != nil {
		return nil, fmt.Errorf("%w: EC x is not base64url", ErrTokenMalformed)
	}
	y, err := decodeBigInt(k.Y)
	if err != nil {
		return nil, fmt.Errorf("%w: EC y is not base64url", ErrTokenMalformed)
	}
	curve := elliptic.P256()
	if !curve.IsOnCurve(x, y) {
		return nil, fmt.Errorf("%w: EC point is not on P-256", ErrTokenMalformed)
	}
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}

// decodeBigInt decodes one base64url unsigned big-endian integer.
func decodeBigInt(value string) (*big.Int, error) {
	raw, err := decodeSegment(value)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, errors.New("empty integer")
	}
	return new(big.Int).SetBytes(raw), nil
}

// validateClaims enforces the registered claims the platform relies on. The
// issuer and audience checks only run when an expectation is configured, but
// sub and iss are always required, which is what `mapClaims` insists on too.
func validateClaims(claims map[string]any, expectedIssuer, expectedAudience string, now time.Time) error {
	subject, _ := claims["sub"].(string)
	issuer, _ := claims["iss"].(string)
	if strings.TrimSpace(subject) == "" || strings.TrimSpace(issuer) == "" {
		return ErrMissingIdentityClaims
	}

	if raw, present := claims["exp"]; present && raw != nil {
		expires, ok := numericDate(raw)
		if !ok {
			return fmt.Errorf("%w: exp is not a numeric date", ErrTokenMalformed)
		}
		if !now.Before(expires) {
			return fmt.Errorf("%w at %s", ErrTokenExpired, expires.UTC().Format(time.RFC3339))
		}
	}
	if raw, present := claims["nbf"]; present && raw != nil {
		notBefore, ok := numericDate(raw)
		if !ok {
			return fmt.Errorf("%w: nbf is not a numeric date", ErrTokenMalformed)
		}
		if now.Before(notBefore) {
			return fmt.Errorf("%w until %s", ErrTokenNotYetValid, notBefore.UTC().Format(time.RFC3339))
		}
	}

	if expectedIssuer != "" && issuer != expectedIssuer {
		return fmt.Errorf("%w: got %q want %q", ErrIssuerMismatch, issuer, expectedIssuer)
	}
	if expectedAudience != "" && !audienceContains(claims["aud"], expectedAudience) {
		return fmt.Errorf("%w: %q is not accepted", ErrAudienceMismatch, expectedAudience)
	}
	return nil
}

// numericDate converts a JSON numeric date (seconds, possibly fractional) to a
// time. It also accepts the integer types a decoded document may carry.
func numericDate(value any) (time.Time, bool) {
	var seconds float64
	switch typed := value.(type) {
	case float64:
		seconds = typed
	case float32:
		seconds = float64(typed)
	case int:
		seconds = float64(typed)
	case int64:
		seconds = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return time.Time{}, false
		}
		seconds = parsed
	default:
		return time.Time{}, false
	}
	if seconds <= 0 {
		return time.Time{}, false
	}
	whole := int64(seconds)
	fraction := seconds - float64(whole)
	return time.Unix(whole, int64(fraction*float64(time.Second))), true
}

// audienceContains reports whether an aud claim (a string or an array of
// strings) contains want.
func audienceContains(value any, want string) bool {
	switch typed := value.(type) {
	case string:
		return typed == want
	case []any:
		for _, item := range typed {
			if candidate, ok := item.(string); ok && candidate == want {
				return true
			}
		}
	case []string:
		for _, candidate := range typed {
			if candidate == want {
				return true
			}
		}
	}
	return false
}

// describeKid keeps key-id diagnostics readable without echoing a token.
func describeKid(kid string) string {
	if strings.TrimSpace(kid) == "" {
		return "(no kid)"
	}
	return kid
}
