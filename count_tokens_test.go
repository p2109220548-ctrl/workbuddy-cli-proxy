package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

func TestCountTokensRPC(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		original string
		minimum  int
	}{
		{name: "translated fallback", minimum: 5},
		{name: "original system, messages and tool schema",
			original: `{"system":[{"type":"text","text":"Keep answers short."}],"messages":[{"role":"user","content":"请帮我核对这段内容"}],"tools":[{"name":"read","input_schema":{"type":"object"}}]}`,
			minimum:  20},
		{name: "binary attachment", original: `{"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"` +
			strings.Repeat("A", 30000) + `"}}]}]}`, minimum: 1024},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := json.Marshal(pluginapi.ExecutorRequest{
				OriginalRequest: []byte(tc.original),
				Payload:         []byte(`{"messages":[{"role":"user","content":"Hello"}]}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := handleMethod(pluginabi.MethodExecutorCountTokens, req)
			if err != nil {
				t.Fatal(err)
			}
			var response struct {
				OK     bool                       `json:"ok"`
				Result pluginapi.ExecutorResponse `json:"result"`
			}
			if err := json.Unmarshal(raw, &response); err != nil || !response.OK {
				t.Fatalf("invalid count RPC response: %s (%v)", raw, err)
			}
			var count struct {
				ID          string `json:"id"`
				InputTokens int    `json:"input_tokens"`
			}
			if err := json.Unmarshal(response.Result.Payload, &count); err != nil ||
				count.ID != countResponseID || count.InputTokens < tc.minimum || count.InputTokens > tc.minimum+85 {
				t.Fatalf("invalid input token count: %+v (%v)", count, err)
			}
		})
	}
}

func TestNormalizeCountTokensResponse(t *testing.T) {
	t.Parallel()
	if !wbRegistration().Capabilities.ResponseAfterTranslator {
		t.Fatal("count response normalizer is not registered")
	}
	for _, id := range []string{countResponseID, "ordinary-completion"} {
		req, err := json.Marshal(pluginapi.ResponseTransformRequest{
			FromFormat: "openai", ToFormat: "claude",
			Body: fmt.Appendf(nil, `{"id":%q,"usage":{"input_tokens":42}}`, id),
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := handleMethod(pluginabi.MethodResponseNormalizeAfter, req)
		if err != nil {
			t.Fatal(err)
		}
		var response struct {
			Result pluginapi.PayloadResponse `json:"result"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			t.Fatal(err)
		}
		want := ""
		if id == countResponseID {
			want = `{"input_tokens":42}`
		}
		if string(response.Result.Body) != want {
			t.Fatalf("normalizer produced %q, want %q", response.Result.Body, want)
		}
	}
}
