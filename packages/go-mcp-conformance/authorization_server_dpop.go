package mcpconformance

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	_ "crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var asDPoPCheckIDs = []string{"sep-1932-as-metadata-alg-values", "sep-1932-as-no-none-alg", "sep-1932-as-token-binding"}
var asSupportedAlgs = []string{"ES256", "ES384", "ES512", "RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "EdDSA"}

type asDPoPKey struct {
	alg        string
	private    any
	public     map[string]string
	thumbprint string
}

func makeASDPoPKey(alg string) (asDPoPKey, error) {
	key := asDPoPKey{alg: alg}
	switch alg {
	case "ES256", "ES384", "ES512":
		curve := elliptic.P256()
		crv := "P-256"
		width := 32
		if alg == "ES384" {
			curve = elliptic.P384()
			crv = "P-384"
			width = 48
		}
		if alg == "ES512" {
			curve = elliptic.P521()
			crv = "P-521"
			width = 66
		}
		private, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			return key, err
		}
		key.private = private
		key.public = map[string]string{"kty": "EC", "crv": crv, "x": base64.RawURLEncoding.EncodeToString(private.X.FillBytes(make([]byte, width))), "y": base64.RawURLEncoding.EncodeToString(private.Y.FillBytes(make([]byte, width)))}
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512":
		private, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return key, err
		}
		key.private = private
		key.public = map[string]string{"kty": "RSA", "n": base64.RawURLEncoding.EncodeToString(private.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(private.E)).Bytes())}
	case "EdDSA":
		public, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return key, err
		}
		key.private = private
		key.public = map[string]string{"kty": "OKP", "crv": "Ed25519", "x": base64.RawURLEncoding.EncodeToString(public)}
	default:
		return key, fmt.Errorf("unsupported DPoP algorithm %s", alg)
	}
	// json.Marshal sorts map keys, which yields the RFC 7638 canonical members.
	canonical, err := json.Marshal(key.public)
	if err != nil {
		return key, err
	}
	digest := sha256.Sum256(canonical)
	key.thumbprint = base64.RawURLEncoding.EncodeToString(digest[:])
	return key, nil
}

func (key asDPoPKey) proof(endpoint, nonce string) (string, error) {
	target, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	target.RawQuery = ""
	target.Fragment = ""
	jti, err := randomURLToken()
	if err != nil {
		return "", err
	}
	header := map[string]any{"typ": "dpop+jwt", "alg": key.alg, "jwk": key.public}
	claims := map[string]any{"htm": "POST", "htu": target.String(), "iat": time.Now().Unix(), "jti": jti}
	if nonce != "" {
		claims["nonce"] = nonce
	}
	headerBytes, _ := json.Marshal(header)
	claimBytes, _ := json.Marshal(claims)
	input := base64.RawURLEncoding.EncodeToString(headerBytes) + "." + base64.RawURLEncoding.EncodeToString(claimBytes)
	var hash crypto.Hash
	switch {
	case strings.HasSuffix(key.alg, "256"):
		hash = crypto.SHA256
	case strings.HasSuffix(key.alg, "384"):
		hash = crypto.SHA384
	case strings.HasSuffix(key.alg, "512"):
		hash = crypto.SHA512
	}
	var digest []byte
	if hash != 0 {
		h := hash.New()
		_, _ = h.Write([]byte(input))
		digest = h.Sum(nil)
	}
	var signature []byte
	switch private := key.private.(type) {
	case *ecdsa.PrivateKey:
		r, s, err := ecdsa.Sign(rand.Reader, private, digest)
		if err != nil {
			return "", err
		}
		width := (private.Curve.Params().BitSize + 7) / 8
		signature = append(r.FillBytes(make([]byte, width)), s.FillBytes(make([]byte, width))...)
	case *rsa.PrivateKey:
		if strings.HasPrefix(key.alg, "PS") {
			signature, err = rsa.SignPSS(rand.Reader, private, hash, digest, nil)
		} else {
			signature, err = rsa.SignPKCS1v15(rand.Reader, private, hash, digest)
		}
		if err != nil {
			return "", err
		}
	case ed25519.PrivateKey:
		signature = ed25519.Sign(private, []byte(input))
	default:
		return "", fmt.Errorf("missing DPoP private key")
	}
	return input + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func asDPoPCheck(id, status, message string) Check {
	check := newCheck(id, id, id, nil)
	check.Status = status
	check.ErrorMessage = message
	check.Source = &CheckSource{IntroducedIn: "2026-07-28"}
	switch id {
	case "sep-1932-as-metadata-alg-values":
		check.SpecReferences = []SpecReference{{ID: "SEP-1932-DPoP", URL: "https://github.com/modelcontextprotocol/modelcontextprotocol/pull/1932"}, {ID: "RFC-9449-authorization-server-metadata", URL: "https://www.rfc-editor.org/rfc/rfc9449.html#section-5.1"}}
	case "sep-1932-as-no-none-alg":
		check.SpecReferences = []SpecReference{{ID: "RFC-9449-dpop-proof-jwt-syntax", URL: "https://www.rfc-editor.org/rfc/rfc9449.html#section-11.6"}}
	case "sep-1932-as-token-binding":
		check.SpecReferences = []SpecReference{{ID: "RFC-9449-public-key-confirmation", URL: "https://www.rfc-editor.org/rfc/rfc9449.html#section-6"}}
	}
	return check
}

func RunAuthorizationServerDPoP(ctx context.Context, options AuthorizationServerOptions, client *http.Client) []Check {
	if client == nil {
		client = http.DefaultClient
	}
	metadata, err := authorizationMetadata(ctx, options.Issuer, client)
	if err != nil {
		return []Check{asDPoPCheck(asDPoPCheckIDs[0], "FAILURE", err.Error()), asDPoPCheck(asDPoPCheckIDs[1], "SKIPPED", "metadata unavailable"), asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", "metadata unavailable")}
	}
	advertised, present := metadata["dpop_signing_alg_values_supported"]
	if !present {
		checks := []Check{}
		for _, id := range asDPoPCheckIDs {
			checks = append(checks, asDPoPCheck(id, "SKIPPED", "authorization server does not advertise DPoP"))
		}
		return checks
	}
	algs, validArray := advertised.([]any)
	checks := []Check{}
	if !validArray || len(algs) == 0 {
		checks = append(checks, asDPoPCheck(asDPoPCheckIDs[0], "FAILURE", "dpop_signing_alg_values_supported must be a non-empty array"))
	} else {
		checks = append(checks, asDPoPCheck(asDPoPCheckIDs[0], "SUCCESS", ""))
	}
	forbidden := []string{}
	for _, raw := range algs {
		alg, ok := raw.(string)
		if ok && (strings.EqualFold(alg, "none") || strings.HasPrefix(strings.ToUpper(alg), "HS")) {
			forbidden = append(forbidden, alg)
		}
	}
	if len(forbidden) > 0 {
		checks = append(checks, asDPoPCheck(asDPoPCheckIDs[1], "FAILURE", "non-asymmetric algorithms: "+strings.Join(forbidden, ", ")))
	} else {
		checks = append(checks, asDPoPCheck(asDPoPCheckIDs[1], "SUCCESS", ""))
	}
	if options.ClientID == "" {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", "client ID required"))
	}
	if metadata["authorization_endpoint"] == nil || metadata["token_endpoint"] == nil {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", "authorization or token endpoint missing"))
	}
	chosen := ""
	if validArray && len(algs) == 0 {
		chosen = "ES256"
	}
	for _, raw := range algs {
		for _, supported := range asSupportedAlgs {
			if raw == supported {
				chosen = supported
				break
			}
		}
		if chosen != "" {
			break
		}
	}
	if chosen == "" {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", "no supported DPoP proof algorithm"))
	}
	code, err := acquireAuthorizationCode(ctx, metadata, options, client)
	if err != nil {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", "could not obtain authorization code: "+err.Error()))
	}
	key, err := makeASDPoPKey(chosen)
	if err != nil {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", err.Error()))
	}
	endpoint := metadata["token_endpoint"].(string)
	proof, err := key.proof(endpoint, "")
	if err != nil {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", err.Error()))
	}
	token, err := exchangeAuthorizationCode(ctx, metadata, options, code, proof, client)
	if err != nil {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", err.Error()))
	}
	if token.status == 400 && token.body["error"] == "use_dpop_nonce" && token.header.Get("DPoP-Nonce") != "" {
		proof, err = key.proof(endpoint, token.header.Get("DPoP-Nonce"))
		if err == nil {
			token, err = exchangeAuthorizationCode(ctx, metadata, options, code, proof, client)
		}
		if err != nil {
			return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", err.Error()))
		}
	}
	if token.status != 200 {
		if token.body["error"] == "invalid_dpop_proof" {
			return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "FAILURE", "server rejected valid DPoP proof"))
		}
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", fmt.Sprintf("token exchange inconclusive: HTTP %d", token.status)))
	}
	access, _ := token.body["access_token"].(string)
	if access == "" {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "FAILURE", "token response has no access_token"))
	}
	tokenType, _ := token.body["token_type"].(string)
	parts := strings.Split(access, ".")
	if len(parts) != 3 {
		if strings.EqualFold(tokenType, "DPoP") {
			return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SKIPPED", "opaque access token cannot be checked for cnf.jkt"))
		}
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "FAILURE", "token_type is not DPoP"))
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "FAILURE", "access token JWT payload invalid"))
	}
	var claims map[string]any
	if json.Unmarshal(decoded, &claims) != nil {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "FAILURE", "access token JWT payload invalid"))
	}
	if !strings.EqualFold(tokenType, "DPoP") || objectField(claims, "cnf")["jkt"] != key.thumbprint {
		return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "FAILURE", "token_type or cnf.jkt does not match DPoP proof key"))
	}
	return append(checks, asDPoPCheck(asDPoPCheckIDs[2], "SUCCESS", ""))
}
