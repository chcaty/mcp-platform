package mcpconformance

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

type dpopProof struct {
	Thumbprint string
	JTI        string
	Nonce      string
}

func normalizeDPoPURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid proof htu")
	}
	return strings.TrimSuffix(strings.ToLower(u.Scheme)+"://"+strings.ToLower(u.Host)+u.EscapedPath(), "/"), nil
}

func validateDPoPProof(raw, method, target, token string) (dpopProof, error) {
	if raw == "" || strings.Contains(raw, ",") {
		return dpopProof{}, fmt.Errorf("missing or duplicate DPoP header")
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return dpopProof{}, fmt.Errorf("DPoP proof is not a JWT")
	}
	var header, claims map[string]any
	for i, output := range []*map[string]any{&header, &claims} {
		data, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil || json.Unmarshal(data, output) != nil {
			return dpopProof{}, fmt.Errorf("invalid DPoP JWT segment")
		}
	}
	if header["typ"] != "dpop+jwt" || header["alg"] != "ES256" {
		return dpopProof{}, fmt.Errorf("unsupported DPoP header")
	}
	jwk := objectField(header, "jwk")
	if jwk["kty"] != "EC" || jwk["crv"] != "P-256" || jwk["d"] != nil {
		return dpopProof{}, fmt.Errorf("invalid public JWK")
	}
	xText, xOK := jwk["x"].(string)
	yText, yOK := jwk["y"].(string)
	if !xOK || !yOK {
		return dpopProof{}, fmt.Errorf("JWK coordinates missing")
	}
	xBytes, xErr := base64.RawURLEncoding.DecodeString(xText)
	yBytes, yErr := base64.RawURLEncoding.DecodeString(yText)
	if xErr != nil || yErr != nil || len(xBytes) != 32 || len(yBytes) != 32 {
		return dpopProof{}, fmt.Errorf("JWK coordinates invalid")
	}
	key := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(xBytes), Y: new(big.Int).SetBytes(yBytes)}
	if !key.Curve.IsOnCurve(key.X, key.Y) {
		return dpopProof{}, fmt.Errorf("JWK point is invalid")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) != 64 {
		return dpopProof{}, fmt.Errorf("DPoP signature malformed")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
		return dpopProof{}, fmt.Errorf("DPoP signature invalid")
	}
	if claims["htm"] != method {
		return dpopProof{}, fmt.Errorf("DPoP htm mismatch")
	}
	proofURL, proofErr := normalizeDPoPURL(fmt.Sprint(claims["htu"]))
	wantedURL, wantedErr := normalizeDPoPURL(target)
	if proofErr != nil || wantedErr != nil || proofURL != wantedURL {
		return dpopProof{}, fmt.Errorf("DPoP htu mismatch")
	}
	iat, ok := claims["iat"].(float64)
	if !ok || absInt64(time.Now().Unix()-int64(iat)) > 300 {
		return dpopProof{}, fmt.Errorf("DPoP iat outside window")
	}
	jti, ok := claims["jti"].(string)
	if !ok || jti == "" {
		return dpopProof{}, fmt.Errorf("DPoP jti missing")
	}
	if token != "" {
		digest := sha256.Sum256([]byte(token))
		if claims["ath"] != base64.RawURLEncoding.EncodeToString(digest[:]) {
			return dpopProof{}, fmt.Errorf("DPoP ath mismatch")
		}
	}
	canonical, _ := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}{"P-256", "EC", xText, yText})
	thumbDigest := sha256.Sum256(canonical)
	thumbprint := base64.RawURLEncoding.EncodeToString(thumbDigest[:])
	if token != "" {
		tokenParts := strings.Split(token, ".")
		if len(tokenParts) != 3 {
			return dpopProof{}, fmt.Errorf("bound access token not a JWT")
		}
		payload, decodeErr := base64.RawURLEncoding.DecodeString(tokenParts[1])
		var tokenClaims map[string]any
		if decodeErr != nil || json.Unmarshal(payload, &tokenClaims) != nil || objectField(tokenClaims, "cnf")["jkt"] != thumbprint {
			return dpopProof{}, fmt.Errorf("proof key does not match token binding")
		}
	}
	nonce, _ := claims["nonce"].(string)
	return dpopProof{Thumbprint: thumbprint, JTI: jti, Nonce: nonce}, nil
}

func absInt64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}

func mintDPoPBoundToken(thumbprint string) string {
	header, _ := json.Marshal(map[string]any{"alg": "none"})
	payload, _ := json.Marshal(map[string]any{"sub": "conformance", "cnf": map[string]string{"jkt": thumbprint}})
	return base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
}
