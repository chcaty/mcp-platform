package mcpconformance

import "fmt"

type authMetadataObservation struct {
	authorizationResource string
	tokenResource         string
	prmResource           string
	authAttempts          int
	grantTypesChecked     bool
	dpopTokenObserved     bool
	dpopTokenValid        bool
	dpopProofError        string
	dpopRSAuthenticated   bool
	dpopNonDPoPScheme     bool
	dpopReplay            bool
	dpopJTICount          int
	dpopASChallenge       bool
	dpopASHonored         bool
	dpopRSChallenge       bool
	dpopRSHonored         bool
}

func finalizeAuthMetadataChecks(version string, config authMetadataConfig, checks []Check, observed authMetadataObservation, authURL string, driveErr error) []Check {
	authorizationResource, tokenResource, prmResource := observed.authorizationResource, observed.tokenResource, observed.prmResource
	authAttempts, grantTypesChecked := observed.authAttempts, observed.grantTypesChecked
	dpopTokenObserved, dpopTokenValid, dpopProofError := observed.dpopTokenObserved, observed.dpopTokenValid, observed.dpopProofError
	dpopRSAuthenticated, dpopNonDPoPScheme, dpopReplay := observed.dpopRSAuthenticated, observed.dpopNonDPoPScheme, observed.dpopReplay
	dpopASChallenge, dpopASHonored := observed.dpopASChallenge, observed.dpopASHonored
	dpopRSChallenge, dpopRSHonored := observed.dpopRSChallenge, observed.dpopRSHonored
	dpopJTICount := observed.dpopJTICount
	expected := []string{"authorization-server-metadata", "client-registration", "authorization-request", "token-request"}
	if config.resourceMismatch || config.offlineAccess != "" || config.issMode != "" || config.metadataMismatch {
		expected = nil
	}
	if config.preRegistered || config.cimd {
		expected = []string{"authorization-server-metadata", "authorization-request", "token-request"}
	}
	if config.prmPath == "/.well-known/oauth-protected-resource/mcp" {
		expected = append([]string{"prm-pathbased-requested"}, expected...)
	}
	for _, id := range expected {
		found := false
		for _, check := range checks {
			if check.ID == id {
				found = true
				break
			}
		}
		if !found {
			check := newCheck(id, "ExpectedCheckMissing", "Expected check missing: "+id, nil)
			check.Status, check.ErrorMessage = "FAILURE", "client did not complete OAuth metadata flow"
			checks = append(checks, check)
		}
	}
	if config.resourceMismatch {
		check := newCheck("resource-mismatch-rejected", "ClientRejectsMismatchedResource", "Client rejects PRM resource from another origin", nil)
		prmSeen := hasCheckID(checks, "prm-pathbased-requested")
		check.Details = map[string]any{"prmRequested": prmSeen, "authorizationRequestMade": authAttempts > 0, "prmResource": "https://evil.example.com/mcp"}
		if !prmSeen {
			check.Status, check.ErrorMessage = "FAILURE", "Not testable: client did not request PRM"
			check.Details["untestable"] = true
		} else if authAttempts > 0 {
			check.Status, check.ErrorMessage = "FAILURE", "client proceeded with authorization after mismatched PRM"
		}
		checks = append(checks, check)
	} else if config.offlineAccess == "" && config.issMode == "" && !config.metadataMismatch && config.dpopMode == "" {
		checks = append(checks, authResourceParameterChecks(authorizationResource, tokenResource, prmResource)...)
	}
	if config.issMode != "" {
		id := issuerCheckID(config.issMode)
		check := newCheck(id, "ClientValidatesISS", "Client validates issuer in authorization response", nil)
		metadataSeen := hasCheckID(checks, "authorization-server-metadata")
		authReached := authAttempts > 0
		tokenSent := hasCheckID(checks, "token-request")
		check.Details = map[string]any{"metadataRequested": metadataSeen, "authReached": authReached, "tokenRequestMade": tokenSent}
		positive := config.issMode == "supported" || config.issMode == "not-advertised"
		if positive && !tokenSent {
			check.Status, check.ErrorMessage = "FAILURE", "client did not proceed to token exchange"
		} else if !positive && (!metadataSeen || !authReached) {
			check.Status, check.ErrorMessage = "FAILURE", "Not testable: client did not retrieve metadata or reach authorization endpoint"
			check.Details["untestable"] = true
		} else if !positive && tokenSent {
			check.Status, check.ErrorMessage = "FAILURE", "client sent code to token endpoint despite invalid iss"
		}
		checks = append(checks, check)
	}
	if config.metadataMismatch {
		check := newCheck("sep-2468-client-validate-metadata-issuer", "ClientValidatesMetadataIssuer", "Client rejects metadata whose issuer differs from well-known URL issuer", nil)
		metadataSeen := hasCheckID(checks, "authorization-server-metadata")
		endpointsUsed := hasCheckID(checks, "client-registration") || hasCheckID(checks, "authorization-request") || hasCheckID(checks, "token-request")
		check.Details = map[string]any{"metadataRequested": metadataSeen, "metadataEndpointsUsed": endpointsUsed, "expectedIssuer": authURL, "metadataIssuer": "https://attacker.example.com"}
		if !metadataSeen {
			check.Status, check.ErrorMessage = "FAILURE", "Not testable: client did not retrieve authorization server metadata"
			check.Details["untestable"] = true
		} else if endpointsUsed {
			check.Status, check.ErrorMessage = "FAILURE", "client used endpoints from mismatched metadata"
		}
		checks = append(checks, check)
	}
	if config.offlineAccess != "" {
		id := "sep-2207-offline-access-requested"
		if config.offlineAccess == "unsupported" {
			id = "sep-2207-offline-access-not-requested"
		}
		if !hasCheckID(checks, id) {
			check := newCheck(id, "ClientOfflineAccess", "Client did not complete authorization flow", nil)
			check.Status, check.ErrorMessage = "FAILURE", "authorization request missing"
			checks = append(checks, check)
		}
		if config.offlineAccess == "supported" && !grantTypesChecked {
			check := newCheck("sep-2207-client-metadata-grant-types", "ClientMetadataGrantTypes", "Client metadata grant types could not be inspected", nil)
			check.Status = "INFO"
			check.Details = map[string]any{"registrationMethod": "unknown"}
			checks = append(checks, check)
		}
	}
	if config.stepUp {
		for _, id := range []string{"scope-step-up-initial", "scope-step-up-escalation"} {
			if !hasCheckID(checks, id) {
				check := newCheck(id, id, "Client did not complete scope step-up", nil)
				check.Status, check.ErrorMessage = "FAILURE", "authorization request missing"
				checks = append(checks, check)
			}
		}
		if version >= "2026-07-28" && !hasCheckID(checks, "sep-2350-scope-union-on-reauth") {
			check := newCheck("sep-2350-scope-union-on-reauth", "ClientScopeUnion", "Client retains prior scope on reauthorization", nil)
			check.Status, check.ErrorMessage = "FAILURE", "second authorization request missing"
			checks = append(checks, check)
		}
	}
	if config.retryLimit {
		check := newCheck("scope-retry-limit", "ClientRetryLimit", "Client limits authorization retries to three", nil)
		if authAttempts == 0 || authAttempts > 3 {
			check.Status, check.ErrorMessage = "FAILURE", fmt.Sprintf("authorization attempts: %d", authAttempts)
		}
		check.Details = map[string]any{"authorizationAttempts": authAttempts, "maxAllowed": 3}
		checks = append(checks, check)
	}
	if config.cimd || config.scopeMode != "" || config.tokenAuthMethod != "" || config.preRegistered {
		id := "cimd-client-id-used"
		if config.scopeMode != "" {
			id = scopeCheckID(config.scopeMode)
		} else if config.tokenAuthMethod != "" {
			id = "token-endpoint-auth-method"
		} else if config.preRegistered {
			id = "pre-registration-auth"
		}
		found := false
		for _, check := range checks {
			if check.ID == id {
				found = true
				break
			}
		}
		if !found {
			check := newCheck(id, "ExpectedCheckMissing", "Client did not reach authorization request", nil)
			check.Status, check.ErrorMessage = "FAILURE", "scope or CIMD behavior was not observed"
			checks = append(checks, check)
		}
	}
	if config.dpopMode != "" {
		dpopCheck := func(id, name, description string, pass bool, message string) {
			check := newCheck(id, name, description, nil)
			if !pass {
				check.Status, check.ErrorMessage = "FAILURE", message
			}
			checks = append(checks, check)
		}
		dpopCheck("sep-1932-client-token-request-proof", "DpopTokenRequestProof", "Token request carries a valid DPoP proof", dpopTokenObserved && dpopTokenValid && dpopProofError == "", "no valid DPoP token-request proof: "+dpopProofError)
		dpopCheck("sep-1932-client-dpop-auth-scheme", "DpopAuthScheme", "Access token is presented using DPoP scheme", dpopRSAuthenticated && !dpopNonDPoPScheme, "client did not present token using DPoP scheme")
		dpopCheck("sep-1932-client-fresh-proof", "DpopFreshProof", "MCP requests carry valid fresh DPoP proofs", dpopRSAuthenticated && dpopProofError == "" && !dpopReplay && dpopJTICount > 0, "missing, malformed or reused DPoP proof: "+dpopProofError)
		if config.dpopMode == "nonce" {
			dpopCheck("sep-1932-client-as-nonce", "DpopAsNonce", "Client honors authorization server DPoP nonce", dpopASChallenge && dpopASHonored, "AS nonce challenge was not honored")
			dpopCheck("sep-1932-client-rs-nonce", "DpopRsNonce", "Client honors MCP server DPoP nonce", dpopRSChallenge && dpopRSHonored, "RS nonce challenge was not honored")
		}
	}
	if driveErr != nil && len(checks) > 0 {
		if checks[0].Details == nil {
			checks[0].Details = map[string]any{}
		}
		checks[0].Details["processError"] = driveErr.Error()
	}
	return checks
}
