package clients

import (
	// Standard Library
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	// LiveKit
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
)

// Constants
const (
	testAPIKey    = "test-api-key"
	testAPISecret = "test-api-secret"
)

func TestLiveKitSIPClientSignsRequests(t *testing.T) {
	// Start a server that keeps the access token
	var token string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		token = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}))
	t.Cleanup(server.Close)

	// Send a request to the server
	url := strings.Replace(server.URL, "http://", "ws://", 1)
	client := NewLiveKitSIPClient(url, testAPIKey, testAPISecret)
	if _, err := client.ListSIPInboundTrunk(t.Context(), &livekit.ListSIPInboundTrunkRequest{}); err != nil {
		t.Fatal(err)
	}

	// Check the token has the API key
	verifier, err := auth.ParseAPIToken(token)
	if err != nil {
		t.Fatal(err)
	}
	if verifier.APIKey() != testAPIKey {
		t.Errorf("expected API key %q, got %q", testAPIKey, verifier.APIKey())
	}

	// Check the token was signed with the secret
	if _, _, err := verifier.Verify(testAPISecret); err != nil {
		t.Errorf("expected a token signed with the secret, got %v", err)
	}
}
