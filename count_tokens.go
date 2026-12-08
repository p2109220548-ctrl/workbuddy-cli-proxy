package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"github.com/tiktoken-go/tokenizer"
)

const countResponseID = "workbuddy-local-input-token-count"

type countRequest struct {
	System   json.RawMessage `json:"system"`
	Messages []struct {
		Role      string          `json:"role"`
		Name      string          `json:"name"`
		Content   json.RawMessage `json:"content"`
		ToolCalls json.RawMessage `json:"tool_calls"`
		Function  json.RawMessage `json:"function_call"`
		Reasoning string          `json:"reasoning_content"`
	} `json:"messages"`
	Tools          json.RawMessage `json:"tools"`
	Functions      json.RawMessage `json:"functions"`
	ToolChoice     json.RawMessage `json:"tool_choice"`
	ResponseFormat json.RawMessage `json:"response_format"`
}

func handleCountTokens(raw []byte) ([]byte, error) {
	var req pluginapi.ExecutorRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	payload := req.OriginalRequest
	if len(payload) == 0 {
		payload = req.Payload
	}
	var input *countRequest
	if err := json.Unmarshal(payload, &input); err != nil || input == nil {
		return nil, &statusError{
			Message: "token counting requires a JSON request object",
			Code:    "invalid_count_request", HTTPStatus: http.StatusBadRequest,
		}
	}
	count, err := estimateInputTokens(input)
	if err != nil {
		return nil, err
	}
	// CPA 8.0.15 sends this response through its normal completion translator.
	// It preserves the response ID and maps prompt_tokens to usage.input_tokens.
	payload = fmt.Appendf(nil, `{"id":%q,"input_tokens":%d,"usage":{"prompt_tokens":%d,"completion_tokens":0,"total_tokens":%d}}`,
		countResponseID, count, count, count)
	return okEnvelope(pluginapi.ExecutorResponse{Payload: payload})
}

func normalizeCountTokensResponse(raw []byte) ([]byte, error) {
	var req pluginapi.ResponseTransformRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	if req.Stream || req.FromFormat != "openai" || req.ToFormat != "claude" {
		return okEnvelope(pluginapi.PayloadResponse{})
	}
	var translated struct {
		ID    string `json:"id"`
		Usage struct {
			InputTokens int `json:"input_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(req.Body, &translated) != nil ||
		translated.ID != countResponseID || translated.Usage.InputTokens < 1 {
		return okEnvelope(pluginapi.PayloadResponse{})
	}
	body := fmt.Appendf(nil, `{"input_tokens":%d}`, translated.Usage.InputTokens)
	return okEnvelope(pluginapi.PayloadResponse{Body: body})
}

func estimateInputTokens(input *countRequest) (int, error) {
	var prompt strings.Builder
	overhead := 3 + 3*len(input.Messages)
	overhead += collectCountContent(&prompt, input.System)
	for _, message := range input.Messages {
		prompt.WriteString(message.Role)
		prompt.WriteByte('\n')
		prompt.WriteString(message.Name)
		prompt.WriteByte('\n')
		overhead += collectCountContent(&prompt, message.Content)
		prompt.WriteString(message.Reasoning)
		prompt.WriteByte('\n')
		appendCountJSON(&prompt, message.ToolCalls, message.Function)
	}
	appendCountJSON(&prompt, input.Tools, input.Functions, input.ToolChoice, input.ResponseFormat)
	// The upstream model tokenizer is not available to this plugin.
	// O200k is the CPA default for OpenAI-compatible models it does not recognize.
	encoder, err := tokenizer.Get(tokenizer.O200kBase)
	if err != nil {
		return 0, err
	}
	count, err := encoder.Count(prompt.String())
	if err != nil {
		return 0, err
	}
	return count + overhead, nil
}

func collectCountContent(prompt *strings.Builder, content json.RawMessage) int {
	if len(content) == 0 || string(content) == "null" {
		return 0
	}
	var plain string
	if json.Unmarshal(content, &plain) == nil {
		prompt.WriteString(plain)
		prompt.WriteByte('\n')
		return 0
	}
	var blocks []json.RawMessage
	if json.Unmarshal(content, &blocks) != nil {
		appendCountJSON(prompt, content)
		return 0
	}
	mediaTokens := 0
	for _, block := range blocks {
		var part struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			Content json.RawMessage `json:"content"`
			Source  struct {
				Type    string          `json:"type"`
				Data    string          `json:"data"`
				Content json.RawMessage `json:"content"`
			} `json:"source"`
		}
		_ = json.Unmarshal(block, &part)
		switch part.Type {
		case "text", "input_text", "output_text":
			prompt.WriteString(part.Text)
			prompt.WriteByte('\n')
		case "tool_result":
			mediaTokens += 4 + collectCountContent(prompt, part.Content)
		case "document":
			switch part.Source.Type {
			case "text":
				prompt.WriteString(part.Source.Data)
				prompt.WriteByte('\n')
			case "content":
				mediaTokens += collectCountContent(prompt, part.Source.Content)
			default:
				mediaTokens += 1024
			}
		case "image", "image_url", "input_image", "audio", "input_audio", "video", "file", "input_file":
			// Estimate media blocks without counting URLs or base64 as text.
			mediaTokens += 1024
		default:
			appendCountJSON(prompt, block)
		}
	}
	return mediaTokens
}

func appendCountJSON(prompt *strings.Builder, values ...json.RawMessage) {
	for _, value := range values {
		if len(value) > 0 {
			prompt.Write(value)
			prompt.WriteByte('\n')
		}
	}
}
