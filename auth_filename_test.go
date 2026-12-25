package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func makeTestJWT(t *testing.T, sub string) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payloadRaw, err := json.Marshal(map[string]any{"sub": sub})
	if err != nil {
		t.Fatalf("marshal jwt payload: %v", err)
	}
	payload := base64.RawURLEncoding.EncodeToString(payloadRaw)
	return header + "." + payload + ".sig"
}

func decodeEnvelopeResult(t *testing.T, raw []byte, out any) {
	t.Helper()
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  any             `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v (raw=%s)", err, string(raw))
	}
	if !env.OK {
		t.Fatalf("expected ok=true, got error=%v (raw=%s)", env.Error, string(raw))
	}
	if err := json.Unmarshal(env.Result, out); err != nil {
		t.Fatalf("decode result: %v (result=%s)", err, string(env.Result))
	}
}

func TestOAuthPollLoginUsesUniquePerAccountFilenames(t *testing.T) {
	origToken := endpointAuthToken
	origAcct := endpointLoginAcct
	defer func() {
		endpointAuthToken = origToken
		endpointLoginAcct = origAcct
	}()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state := r.URL.Query().Get("state")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			switch state {
			case "state-a":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"accessToken":  makeTestJWT(t, "uid-a"),
						"refreshToken": "refresh-a",
						"expiresIn":    3600,
						"domain":       "www.codebuddy.cn",
					},
				})
			case "state-b":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"accessToken":  makeTestJWT(t, "uid-b"),
						"refreshToken": "refresh-b",
						"expiresIn":    3600,
						"domain":       "www.codebuddy.cn",
					},
				})
			case "state-jwt-fallback":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"accessToken":  makeTestJWT(t, "jwt-sub-123"),
						"refreshToken": "refresh-jwt",
						"expiresIn":    3600,
						"domain":       "www.codebuddy.cn",
					},
				})
			case "state-opaque":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{
						"accessToken":  "opaque-access-token-xyz",
						"refreshToken": "opaque-refresh-token-xyz",
						"expiresIn":    3600,
						"domain":       "www.codebuddy.cn",
					},
				})
			}
		case "/account":
			switch state {
			case "state-a":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{"uid": "uid-a", "nickname": "User A"},
				})
			case "state-b":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"data": map[string]any{"uid": "uid-b", "nickname": "User B"},
				})
			default:
				http.Error(w, "account endpoint unavailable", http.StatusInternalServerError)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	endpointAuthToken = srv.URL + "/token?state="
	endpointLoginAcct = srv.URL + "/account?state="

	poll := func(state string) pluginapi.AuthLoginPollResponse {
		loginStates.Store(state, &loginCtx{
			client:  srv.Client(),
			expires: time.Now().Add(time.Minute),
		})
		reqRaw, _ := json.Marshal(pluginapi.AuthLoginPollRequest{
			State: state,
			Host:  pluginapi.HostConfigSummary{AuthDir: t.TempDir()},
		})
		respRaw, err := handlePollLogin(reqRaw)
		if err != nil {
			t.Fatalf("handlePollLogin(%s): %v", state, err)
		}
		var resp pluginapi.AuthLoginPollResponse
		decodeEnvelopeResult(t, respRaw, &resp)
		if resp.Status != pluginapi.AuthLoginStatusSuccess {
			t.Fatalf("state %s status=%q message=%q, want success", state, resp.Status, resp.Message)
		}
		return resp
	}

	respA := poll("state-a")
	respB := poll("state-b")
	if respA.Auth.FileName != "workbuddy-uid-a.json" {
		t.Fatalf("account A fileName=%q, want workbuddy-uid-a.json", respA.Auth.FileName)
	}
	if respB.Auth.FileName != "workbuddy-uid-b.json" {
		t.Fatalf("account B fileName=%q, want workbuddy-uid-b.json", respB.Auth.FileName)
	}
	if respA.Auth.FileName == respB.Auth.FileName {
		t.Fatalf("distinct OAuth accounts collided on fileName=%q", respA.Auth.FileName)
	}
	if respA.Auth.ID == respB.Auth.ID {
		t.Fatalf("distinct OAuth accounts collided on ID=%q", respA.Auth.ID)
	}

	respJWT := poll("state-jwt-fallback")
	if respJWT.Auth.FileName != "workbuddy-jwt-sub-123.json" {
		t.Fatalf("JWT fallback fileName=%q, want workbuddy-jwt-sub-123.json", respJWT.Auth.FileName)
	}
	if respJWT.Auth.ID != "workbuddy-jwt-sub-123" {
		t.Fatalf("JWT fallback ID=%q, want workbuddy-jwt-sub-123", respJWT.Auth.ID)
	}

	respOpaque := poll("state-opaque")
	if respOpaque.Auth.FileName == authFileName || !strings.HasPrefix(respOpaque.Auth.FileName, "workbuddy-") || !strings.HasSuffix(respOpaque.Auth.FileName, ".json") {
		t.Fatalf("opaque fallback fileName=%q, want unique workbuddy-<hash>.json", respOpaque.Auth.FileName)
	}
}

func TestHandleRefreshAuthClearsFileNameToPreserveHostName(t *testing.T) {
	origRefresh := endpointTokenRefresh
	defer func() { endpointTokenRefresh = origRefresh }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"accessToken":  "new-access-token",
				"refreshToken": "new-refresh-token",
				"expiresIn":    7200,
				"domain":       "www.codebuddy.cn",
			},
		})
	}))
	defer srv.Close()

	endpointTokenRefresh = srv.URL + "/refresh"

	// 1) API key refresh must leave FileName empty.
	apiKeyStorage, _ := json.Marshal(map[string]any{
		"type":      providerName,
		"auth_type": authTypeAPIKey,
		"api_key":   "wb-test-key-1234567890",
		"prefix":    "ak1",
	})
	apiReqRaw, _ := json.Marshal(pluginapi.AuthRefreshRequest{
		AuthID:      "workbuddy-key-custom.json",
		StorageJSON: apiKeyStorage,
	})
	apiRespRaw, err := handleRefreshAuth(apiReqRaw)
	if err != nil {
		t.Fatalf("handleRefreshAuth(api_key): %v", err)
	}
	var apiResp pluginapi.AuthRefreshResponse
	decodeEnvelopeResult(t, apiRespRaw, &apiResp)
	if apiResp.Auth.FileName != "" {
		t.Fatalf("api_key refresh FileName=%q, want empty string so host preserves existing name", apiResp.Auth.FileName)
	}
	if apiResp.Auth.Prefix != "ak1" {
		t.Fatalf("api_key refresh Prefix=%q, want ak1", apiResp.Auth.Prefix)
	}

	// 2) OAuth refresh must leave FileName empty and preserve UID & host fields.
	oauthStorage, _ := json.Marshal(map[string]any{
		"type":      providerName,
		"auth_type": authTypeOAuth,
		"auth": map[string]any{
			"accessToken":  "old-access",
			"refreshToken": "old-refresh",
			"expiresAt":    1000,
			"domain":       "www.codebuddy.cn",
		},
		"account": map[string]any{
			"uid":      "uid-second-account",
			"nickname": "Second",
		},
		"priority": 7,
	})
	oauthReqRaw, _ := json.Marshal(pluginapi.AuthRefreshRequest{
		AuthID:      "workbuddy-second.json",
		StorageJSON: oauthStorage,
		Metadata:    map[string]any{"prefix": "wb2"},
	})
	oauthRespRaw, err := handleRefreshAuth(oauthReqRaw)
	if err != nil {
		t.Fatalf("handleRefreshAuth(oauth): %v", err)
	}
	var oauthResp pluginapi.AuthRefreshResponse
	decodeEnvelopeResult(t, oauthRespRaw, &oauthResp)
	if oauthResp.Auth.FileName != "" {
		t.Fatalf("oauth refresh FileName=%q, want empty string so host preserves existing name", oauthResp.Auth.FileName)
	}
	if oauthResp.Auth.ID != "workbuddy-uid-second-account" {
		t.Fatalf("oauth refresh ID=%q, want workbuddy-uid-second-account", oauthResp.Auth.ID)
	}
	if oauthResp.Auth.Prefix != "wb2" {
		t.Fatalf("oauth refresh Prefix=%q, want wb2", oauthResp.Auth.Prefix)
	}
}

func TestHandleParseAuthPreservesUploadedFileName(t *testing.T) {
	rawStorage, _ := json.Marshal(map[string]any{
		"type":      providerName,
		"auth_type": authTypeOAuth,
		"auth": map[string]any{
			"accessToken":  "tok-1",
			"refreshToken": "ref-1",
			"domain":       "www.codebuddy.cn",
		},
		"account": map[string]any{
			"uid": "uid-custom",
		},
	})
	reqRaw, _ := json.Marshal(pluginapi.AuthParseRequest{
		Provider: providerName,
		FileName: "workbuddy-account-2.json",
		RawJSON:  rawStorage,
	})
	respRaw, err := handleParseAuth(reqRaw)
	if err != nil {
		t.Fatalf("handleParseAuth: %v", err)
	}
	var resp pluginapi.AuthParseResponse
	decodeEnvelopeResult(t, respRaw, &resp)
	if !resp.Handled {
		t.Fatalf("expected Handled=true")
	}
	if resp.Auth.FileName != "workbuddy-account-2.json" {
		t.Fatalf("parse FileName=%q, want workbuddy-account-2.json", resp.Auth.FileName)
	}
}

func TestSanitizeAuthFileSegment(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"ac9e93bf-a8f1-4c82-824f-f94ff90aad6f": "ac9e93bf-a8f1-4c82-824f-f94ff90aad6f",
		"../foo:bar/baz ":                      "foo-bar-baz",
		"  user@corp.cn  ":                     "user-corp.cn",
		"///":                                  "",
	}
	for in, want := range cases {
		if got := sanitizeAuthFileSegment(in); got != want {
			t.Fatalf("sanitizeAuthFileSegment(%q)=%q, want %q", in, got, want)
		}
	}
}
