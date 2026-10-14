package mcpconformance

import (
	"net/http"
	"net/http/httptest"
	"sync"
)

// authMetadataFixture owns the two test servers and all observations they share.
type authMetadataFixture struct {
	mu                                                                                 sync.Mutex
	config                                                                             authMetadataConfig
	version                                                                            string
	checks                                                                             []Check
	authorizationResource, tokenResource, prmResource, codeChallenge                   string
	boundToken                                                                         string
	dpopTokenObserved, dpopTokenValid, dpopASChallenge, dpopASHonored                  bool
	dpopRSChallenge, dpopRSHonored, dpopRSAuthenticated, dpopNonDPoPScheme, dpopReplay bool
	dpopProofError                                                                     string
	dpopJTIs                                                                           map[string]bool
	authAttempts, tokenSerial, authenticatedRequests                                   int
	lastAuthScopes                                                                     []string
	tokenScopes                                                                        map[string][]string
	grantTypesChecked                                                                  bool
	auth, protected                                                                    *httptest.Server
}

func newAuthMetadataFixture(version string, config authMetadataConfig) *authMetadataFixture {
	f := &authMetadataFixture{
		config:      config,
		version:     version,
		dpopJTIs:    make(map[string]bool),
		tokenScopes: make(map[string][]string),
	}
	f.auth = httptest.NewServer(http.HandlerFunc(f.serveAuthorization))
	f.protected = httptest.NewServer(http.HandlerFunc(f.serveProtected))
	return f
}

func (f *authMetadataFixture) close() {
	f.protected.Close()
	f.auth.Close()
}

func (f *authMetadataFixture) add(check Check) {
	f.mu.Lock()
	f.checks = append(f.checks, check)
	f.mu.Unlock()
}

func (f *authMetadataFixture) snapshot() ([]Check, authMetadataObservation) {
	f.mu.Lock()
	defer f.mu.Unlock()
	checks := append([]Check(nil), f.checks...)
	return checks, authMetadataObservation{
		authorizationResource: f.authorizationResource,
		tokenResource:         f.tokenResource,
		prmResource:           f.prmResource,
		authAttempts:          f.authAttempts,
		grantTypesChecked:     f.grantTypesChecked,
		dpopTokenObserved:     f.dpopTokenObserved,
		dpopTokenValid:        f.dpopTokenValid,
		dpopProofError:        f.dpopProofError,
		dpopRSAuthenticated:   f.dpopRSAuthenticated,
		dpopNonDPoPScheme:     f.dpopNonDPoPScheme,
		dpopReplay:            f.dpopReplay,
		dpopJTICount:          len(f.dpopJTIs),
		dpopASChallenge:       f.dpopASChallenge,
		dpopASHonored:         f.dpopASHonored,
		dpopRSChallenge:       f.dpopRSChallenge,
		dpopRSHonored:         f.dpopRSHonored,
	}
}
