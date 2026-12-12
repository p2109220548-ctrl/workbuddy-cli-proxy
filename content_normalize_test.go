package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// -----------------------------------------------------------------------------
// helpers
// -----------------------------------------------------------------------------

// pdfBase64 is a tiny but structurally valid "PDF-looking" payload. The plugin
// never parses PDFs, so bytes only need to be binary and non-textual.
var pdfBase64 = base64.StdEncoding.EncodeToString([]byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n1 0 obj\n<<>>\nendobj\n"))

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

// decodeUpstreamBody parses a normalized request body and fails the test when
// any content part still carries a type the upstream rejects.
func decodeUpstreamBody(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("upstream body is not JSON: %v (%s)", err, raw)
	}
	assertNoRejectedPartTypes(t, obj)
	return obj
}

// assertNoRejectedPartTypes walks messages[*].content and fails on any type
// outside the upstream allowlist ("text" / "image_url").
func assertNoRejectedPartTypes(t *testing.T, obj map[string]any) {
	t.Helper()
	if raw, ok := obj["messages"]; ok {
		lower := strings.ToLower(string(mustJSON(t, raw)))
		for _, banned := range []string{`"type":"file"`, `"type": "file"`, `"type":"input_file"`, `"type": "input_file"`, `"type":"document"`, `"type": "document"`, `"type":"audio"`, `"type":"input_audio"`, `"type":"video"`} {
			if strings.Contains(lower, banned) {
				t.Fatalf("upstream body still contains %s: %s", banned, mustJSON(t, obj["messages"]))
			}
		}
		messages, _ := obj["messages"].([]any)
		for i, m := range messages {
			msg, _ := m.(map[string]any)
			content, ok := msg["content"].([]any)
			if !ok {
				continue
			}
			for j, p := range content {
				part, ok := p.(map[string]any)
				if !ok {
					t.Fatalf("messages[%d].content[%d] is not an object: %#v", i, j, p)
				}
				partType, _ := part["type"].(string)
				switch partType {
				case "text", "image_url":
				default:
					t.Fatalf("messages[%d].content[%d] has rejected type %q", i, j, partType)
				}
			}
		}
	}
}

// contentTexts returns every text part of one message, in order.
func contentTexts(t *testing.T, obj map[string]any, messageIndex int) []string {
	t.Helper()
	messages, _ := obj["messages"].([]any)
	if messageIndex >= len(messages) {
		t.Fatalf("no message %d (have %d)", messageIndex, len(messages))
	}
	msg, _ := messages[messageIndex].(map[string]any)
	content, _ := msg["content"].([]any)
	out := make([]string, 0, len(content))
	for _, p := range content {
		if part, ok := p.(map[string]any); ok {
			if text, ok := part["text"].(string); ok {
				out = append(out, text)
			}
		}
	}
	return out
}

func joinTexts(texts []string) string { return strings.Join(texts, "\n") }

// -----------------------------------------------------------------------------
// unit tests: block allowlist
// -----------------------------------------------------------------------------

// TestSanitizeFilePartPDFPlaceholder covers the reported failure: an Anthropic
// document translated by CPA into an OpenAI `file` part with a PDF data URL.
func TestSanitizeFilePartPDFPlaceholder(t *testing.T) {
	t.Parallel()
	body := []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":[` +
		`{"type":"text","text":"What is this document?"},` +
		`{"type":"file","file":{"filename":"cw2.pdf","file_data":"data:application/pdf;base64,` + pdfBase64 + `"}}]}]}`)

	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)

	texts := contentTexts(t, obj, 0)
	if len(texts) != 2 {
		t.Fatalf("content parts = %d, want 2 (%v)", len(texts), texts)
	}
	if texts[0] != "What is this document?" {
		t.Fatalf("first text = %q", texts[0])
	}
	if !strings.Contains(texts[1], "[document omitted") ||
		!strings.Contains(texts[1], "application/pdf") ||
		!strings.Contains(texts[1], `filename="cw2.pdf"`) {
		t.Fatalf("placeholder = %q, want explicit omission notice with media type and filename", texts[1])
	}
	if stats.total() != 1 {
		t.Fatalf("stats = %q, want one rewritten block", stats.summary())
	}
	if !strings.Contains(stats.summary(), "file:placeholder=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
	// The upstream body must not carry the base64 payload at all.
	if strings.Contains(string(out), pdfBase64) {
		t.Fatal("PDF base64 leaked into the upstream body")
	}
}

// TestSanitizeFileIDPlaceholder covers a `file` part that only references an
// opaque upstream id (no inline bytes): the model must be told it was dropped.
func TestSanitizeFileIDPlaceholder(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"file","file":{"file_id":"file-abc123","filename":"report.xlsx"}}]}]}`)

	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 {
		t.Fatalf("content parts = %d, want 1", len(texts))
	}
	if !strings.Contains(texts[0], "file_id=\"file-abc123\"") {
		t.Fatalf("placeholder = %q, want the file id echoed", texts[0])
	}
	if !strings.Contains(texts[0], `filename="report.xlsx"`) {
		t.Fatalf("placeholder = %q, want the filename echoed", texts[0])
	}
	if !strings.Contains(stats.summary(), "file:placeholder=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// TestSanitizeFilePartTextDataURL proves textual attachments survive as text.
func TestSanitizeFilePartTextDataURL(t *testing.T) {
	t.Parallel()
	payload := base64.StdEncoding.EncodeToString([]byte("line one\nline two"))
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"file","file":{"filename":"notes.txt","file_data":"data:text/plain;base64,` + payload + `"}}]}]}`)

	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 || texts[0] != "line one\nline two" {
		t.Fatalf("texts = %#v, want decoded text file", texts)
	}
	if !strings.Contains(stats.summary(), "file:text=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// TestSanitizeInputFilePart covers the Responses-API spelling of `file`.
func TestSanitizeInputFilePart(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"input_file","file_data":"data:application/pdf;base64,` + pdfBase64 + `","filename":"a.pdf"}]}]}`)

	out, _ := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 || !strings.Contains(texts[0], "[document omitted") {
		t.Fatalf("texts = %#v", texts)
	}
}

// TestSanitizeDocumentPDFPlaceholder covers a document block that reaches the
// plugin untranslated (Anthropic passthrough shapes).
func TestSanitizeDocumentPDFPlaceholder(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"text","text":"Summarize"},` +
		`{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"` + pdfBase64 + `"},"title":"lecture.pdf"}]}]}`)

	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 2 {
		t.Fatalf("content parts = %d, want 2", len(texts))
	}
	if !strings.Contains(texts[1], "[document omitted") || !strings.Contains(texts[1], "application/pdf") {
		t.Fatalf("placeholder = %q", texts[1])
	}
	if !strings.Contains(texts[1], `filename="lecture.pdf"`) {
		t.Fatalf("placeholder = %q, want the title echoed as filename", texts[1])
	}
	if !strings.Contains(stats.summary(), "document:placeholder=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// TestSanitizeDocumentTextPlainDecoded covers document/source.type=base64
// with a textual media type.
func TestSanitizeDocumentTextPlainDecoded(t *testing.T) {
	t.Parallel()
	payload := base64.StdEncoding.EncodeToString([]byte("chapter 1: HCI basics"))
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"document","source":{"type":"base64","media_type":"text/plain","data":"` + payload + `"}}]}]}`)

	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 || texts[0] != "chapter 1: HCI basics" {
		t.Fatalf("texts = %#v", texts)
	}
	if !strings.Contains(stats.summary(), "document:text=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// TestSanitizeDocumentSourceText covers document/source.type=text.
func TestSanitizeDocumentSourceText(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"inline body"}}]}]}`)

	out, _ := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 || texts[0] != "inline body" {
		t.Fatalf("texts = %#v", texts)
	}
}

// TestSanitizeKeepsImageURL asserts the working vision path is untouched.
func TestSanitizeKeepsImageURL(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"text","text":"what is this?"},` +
		`{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo=","detail":"high"}}]}]}`)

	out, stats := sanitizeRequestForUpstream(body)
	if string(out) != string(body) {
		t.Fatalf("a clean image request was rewritten: %s", out)
	}
	obj := decodeUpstreamBody(t, out)
	messages, _ := obj["messages"].([]any)
	msg, _ := messages[0].(map[string]any)
	content, _ := msg["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("content parts = %d, want 2", len(content))
	}
	image, _ := content[1].(map[string]any)
	imageURL, _ := image["image_url"].(map[string]any)
	if imageURL["url"] != "data:image/png;base64,iVBORw0KGgo=" {
		t.Fatalf("image_url = %#v", image["image_url"])
	}
	if imageURL["detail"] != "high" {
		t.Fatalf("detail = %#v", imageURL["detail"])
	}
	if stats.total() != 0 {
		t.Fatalf("stats = %q, want no rewrites for a clean image request", stats.summary())
	}
}

// TestSanitizeBareImageURLString normalizes a string-valued image_url.
func TestSanitizeBareImageURLString(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"image_url","image_url":"https://example.test/cat.png"}]}]}`)
	out, _ := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	messages, _ := obj["messages"].([]any)
	msg, _ := messages[0].(map[string]any)
	content, _ := msg["content"].([]any)
	part, _ := content[0].(map[string]any)
	imageURL, ok := part["image_url"].(map[string]any)
	if !ok {
		t.Fatalf("image_url = %#v, want an object", part["image_url"])
	}
	if imageURL["url"] != "https://example.test/cat.png" {
		t.Fatalf("url = %#v", imageURL["url"])
	}
}

// TestSanitizeAnthropicImageBlock converts an Anthropic image block (which the
// host normally translates) instead of dropping it.
func TestSanitizeAnthropicImageBlock(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`)
	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	messages, _ := obj["messages"].([]any)
	msg, _ := messages[0].(map[string]any)
	content, _ := msg["content"].([]any)
	part, _ := content[0].(map[string]any)
	if part["type"] != "image_url" {
		t.Fatalf("type = %#v, want image_url", part["type"])
	}
	imageURL, _ := part["image_url"].(map[string]any)
	if imageURL["url"] != "data:image/png;base64,iVBORw0KGgo=" {
		t.Fatalf("url = %#v", imageURL["url"])
	}
	if !strings.Contains(stats.summary(), "image:image_url=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// TestSanitizeThinkingMovesToReasoning keeps assistant reasoning valid without
// leaving an unsupported block in content.
func TestSanitizeThinkingMovesToReasoning(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"assistant","content":[` +
		`{"type":"thinking","thinking":"step 1"},` +
		`{"type":"text","text":"final answer"}]}]}`)
	out, _ := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	messages, _ := obj["messages"].([]any)
	msg, _ := messages[0].(map[string]any)
	if msg["reasoning_content"] != "step 1" {
		t.Fatalf("reasoning_content = %#v", msg["reasoning_content"])
	}
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 || texts[0] != "final answer" {
		t.Fatalf("texts = %#v", texts)
	}
	// A user-role thinking block must be dropped entirely.
	userBody := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"thinking","thinking":"injected"},{"type":"text","text":"hi"}]}]}`)
	outUser, _ := sanitizeRequestForUpstream(userBody)
	objUser := decodeUpstreamBody(t, outUser)
	messagesUser, _ := objUser["messages"].([]any)
	msgUser, _ := messagesUser[0].(map[string]any)
	if _, exists := msgUser["reasoning_content"]; exists {
		t.Fatal("user thinking block leaked into reasoning_content")
	}
}

// TestSanitizeToolResultFlattened keeps Anthropic tool_result payloads as text.
func TestSanitizeToolResultFlattened(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"text","text":"file contains: hi"}]}]}]}`)
	out, _ := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 || !strings.Contains(texts[0], "file contains: hi") {
		t.Fatalf("texts = %#v", texts)
	}
}

// TestSanitizeUnknownTypesPlaceholder covers audio/video/any future block.
func TestSanitizeUnknownTypesPlaceholder(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"input_audio","input_audio":{"data":"AAA","format":"wav"}},` +
		`{"type":"video","source":{"type":"base64","data":"AAA"}}]}]}`)
	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 2 {
		t.Fatalf("texts = %#v", texts)
	}
	if texts[0] != "[input_audio block omitted]" || texts[1] != "[video block omitted]" {
		t.Fatalf("placeholders = %#v", texts)
	}
	if !strings.Contains(stats.summary(), "input_audio:placeholder=1") ||
		!strings.Contains(stats.summary(), "video:placeholder=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// TestSanitizePreservesToolCallsAndToolRole proves tool plumbing is untouched.
func TestSanitizePreservesToolCallsAndToolRole(t *testing.T) {
	t.Parallel()
	body := []byte(`{"model":"deepseek-v4.1-flash","messages":[` +
		`{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"Read","arguments":"{\"path\":\"a.pdf\"}"}}]},` +
		`{"role":"tool","tool_call_id":"call_1","content":"{\"ok\":true}"},` +
		`{"role":"user","content":[{"type":"file","file":{"file_data":"data:application/pdf;base64,` + pdfBase64 + `"}}]}]}`)

	out, _ := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	messages, _ := obj["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(messages))
	}
	assistant, _ := messages[0].(map[string]any)
	toolCalls, _ := assistant["tool_calls"].([]any)
	if len(toolCalls) != 1 {
		t.Fatalf("tool_calls = %#v", assistant["tool_calls"])
	}
	call, _ := toolCalls[0].(map[string]any)
	function, _ := call["function"].(map[string]any)
	if call["id"] != "call_1" || function["name"] != "Read" {
		t.Fatalf("tool call = %#v", call)
	}
	toolMessage, _ := messages[1].(map[string]any)
	if toolMessage["role"] != "tool" || toolMessage["tool_call_id"] != "call_1" {
		t.Fatalf("tool message = %#v", toolMessage)
	}
	if toolMessage["content"] != `{"ok":true}` {
		t.Fatalf("tool content = %#v", toolMessage["content"])
	}
}

// TestSanitizeStringContentStaysString keeps plain prompts byte-compatible.
func TestSanitizeStringContentStaysString(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":"plain prompt"}]}`)
	out, stats := sanitizeRequestForUpstream(body)
	if string(out) != string(body) {
		t.Fatalf("clean payload was rewritten: %s", out)
	}
	if stats.total() != 0 {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// TestSanitizeUntypedTextBlock covers compatibility blocks without a type.
func TestSanitizeUntypedTextBlock(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[{"text":"legacy shape"}]}]}`)
	out, _ := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	texts := contentTexts(t, obj, 0)
	if len(texts) != 1 || texts[0] != "legacy shape" {
		t.Fatalf("texts = %#v", texts)
	}
}

// TestSanitizeIdempotent proves a second pass changes nothing.
func TestSanitizeIdempotent(t *testing.T) {
	t.Parallel()
	body := []byte(`{"messages":[{"role":"user","content":[` +
		`{"type":"text","text":"hi"},` +
		`{"type":"file","file":{"file_data":"data:application/pdf;base64,` + pdfBase64 + `"}},` +
		`{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"` + pdfBase64 + `"}},` +
		`{"type":"image_url","image_url":{"url":"https://example.test/a.png"}}]}]}`)
	first, _ := sanitizeRequestForUpstream(body)
	second, stats := sanitizeRequestForUpstream(first)
	if string(first) != string(second) {
		t.Fatalf("second pass changed the payload:\n1: %s\n2: %s", first, second)
	}
	if stats.total() != 0 {
		t.Fatalf("second pass rewrote %q", stats.summary())
	}
}

// TestSanitizeReplayHistoryWithPDF is the reported core scenario: a session
// whose history already contains a PDF, plus a new user turn.
func TestSanitizeReplayHistoryWithPDF(t *testing.T) {
	t.Parallel()
	body := []byte(`{"model":"deepseek-v4.1-flash","messages":[` +
		`{"role":"user","content":[{"type":"text","text":"What is this document?"},{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"` + pdfBase64 + `"}}]},` +
		`{"role":"assistant","content":[{"type":"text","text":"It is a PDF about HCI."}]},` +
		`{"role":"user","content":[{"type":"text","text":"Now summarize it in one line."}]}]}`)

	out, stats := sanitizeRequestForUpstream(body)
	obj := decodeUpstreamBody(t, out)
	messages, _ := obj["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(messages))
	}
	if texts := contentTexts(t, obj, 0); len(texts) != 2 || !strings.Contains(texts[1], "[document omitted") {
		t.Fatalf("history texts = %#v", texts)
	}
	if texts := contentTexts(t, obj, 2); len(texts) != 1 || texts[0] != "Now summarize it in one line." {
		t.Fatalf("new turn texts = %#v", texts)
	}
	if !strings.Contains(stats.summary(), "document:placeholder=1") {
		t.Fatalf("stats = %q", stats.summary())
	}
}

// -----------------------------------------------------------------------------
// unit tests: helpers
// -----------------------------------------------------------------------------

func TestIsTextualMediaType(t *testing.T) {
	t.Parallel()
	textual := []string{
		"text/plain", "text/markdown", "text/csv", "text/html; charset=utf-8",
		"message/rfc822", "application/json", "application/manifest+json",
		"application/xml", "application/yaml", "application/toml",
	}
	for _, mt := range textual {
		if !isTextualMediaType(mt) {
			t.Fatalf("%q should be textual", mt)
		}
	}
	binary := []string{
		"", "application/pdf", "image/png", "application/octet-stream",
		"application/zip", "audio/mpeg", "video/mp4", "application/vnd.ms-excel",
	}
	for _, mt := range binary {
		if isTextualMediaType(mt) {
			t.Fatalf("%q should not be textual", mt)
		}
	}
}

func TestDecodeBase64Any_LineWrappedAndURLSafe(t *testing.T) {
	t.Parallel()
	want := "hello world"
	raw, err := decodeBase64Any(base64.URLEncoding.EncodeToString([]byte(want)))
	if err != nil || string(raw) != want {
		t.Fatalf("url-safe decode = %q, %v", raw, err)
	}
	wrapped := "aGVs\r\nbG8g\nd29y\tbGQ="
	raw, err = decodeBase64Any(wrapped)
	if err != nil || string(raw) != want {
		t.Fatalf("wrapped decode = %q, %v", raw, err)
	}
	if _, err := decodeBase64Any("!!!"); err == nil {
		t.Fatal("invalid base64 decoded without error")
	}
}

func TestTextualPayload(t *testing.T) {
	t.Parallel()
	encoded := base64.StdEncoding.EncodeToString([]byte("hi there"))
	if got, ok := textualPayload("data:text/plain;base64," + encoded); !ok || got != "hi there" {
		t.Fatalf("textualPayload = %q, %v", got, ok)
	}
	if got, ok := textualPayload("data:text/plain,hi%20there"); !ok || got != "hi there" {
		t.Fatalf("percent-encoded payload = %q, %v", got, ok)
	}
	if _, ok := textualPayload("data:application/pdf;base64," + encoded); ok {
		t.Fatal("PDF data URL treated as text")
	}
	if _, ok := textualPayload("raw-bytes-no-scheme"); ok {
		t.Fatal("non data URL treated as text")
	}
}

func TestContentNormalizationStatsSummary(t *testing.T) {
	t.Parallel()
	var stats contentNormalizationStats
	stats.add("file", "placeholder")
	stats.add("document", "placeholder")
	stats.add("file", "placeholder")
	if got := stats.summary(); got != "document:placeholder=1,file:placeholder=2" {
		t.Fatalf("summary = %q", got)
	}
	if stats.total() != 3 {
		t.Fatalf("total = %d", stats.total())
	}
	stats.add("", "dropped")
	if got := stats.summary(); !strings.Contains(got, "(none):dropped=1") {
		t.Fatalf("summary = %q", got)
	}
}

// -----------------------------------------------------------------------------
// integration tests: fake upstream + both executor paths
// -----------------------------------------------------------------------------

// fakeUpstream records the bodies CodeBuddy would receive and replies with a
// minimal SSE stream (the plugin always streams upstream).
type fakeUpstream struct {
	server  *httptest.Server
	bodies  [][]byte
	reject  func(body []byte) string // returns a non-empty 400 msg to reject
	handled int
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	t.Helper()
	up := &fakeUpstream{}
	up.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		up.bodies = append(up.bodies, body)
		up.handled++
		if up.reject != nil {
			if msg := up.reject(body); msg != "" {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"code":11101,"msg":"Parse message failed: unsupported content type at index 1: `+msg+`"}`)
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"deepseek-v4.1-flash\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"chatcmpl-test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"deepseek-v4.1-flash\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.server.Close)
	return up
}

// codeBuddyReject mimics the upstream parser: `file`/`document` parts fail.
func codeBuddyReject(body []byte) string {
	var obj map[string]any
	if json.Unmarshal(body, &obj) != nil {
		return ""
	}
	messages, _ := obj["messages"].([]any)
	for _, m := range messages {
		msg, _ := m.(map[string]any)
		content, _ := msg["content"].([]any)
		for i, p := range content {
			part, _ := p.(map[string]any)
			switch part["type"] {
			case "file", "input_file", "document", "audio", "input_audio", "video":
				return fmt.Sprintf("%v@%d", part["type"], i)
			}
		}
	}
	return ""
}

// storedAuthJSON is a synthetic API-key credential (no real key material).
const storedAuthJSON = `{"type":"workbuddy","auth_type":"api_key","api_key":"test-placeholder-key","user_id":"anonymous","domain":"copilot.tencent.com"}`

// withFakeEndpoint points the plugin's hard-coded upstream at the test server.
func withFakeEndpoint(t *testing.T, serverURL string) {
	t.Helper()
	original := endpointChat
	endpointChat = serverURL + "/v2/chat/completions"
	t.Cleanup(func() { endpointChat = original })
}

// executorRequest builds the host RPC request for one executor call.
func executorRequest(t *testing.T, clientBody []byte, stream bool) []byte {
	t.Helper()
	req := map[string]any{
		"Model":           "deepseek-v4.1-flash",
		"Format":          "chat-completions",
		"Stream":          stream,
		"OriginalRequest": clientBody,
		"Payload":         clientBody,
		"StorageJSON":     []byte(storedAuthJSON),
		"Metadata":        map[string]any{"request_path": "/v1/messages"},
	}
	if stream {
		// No stream_id: exercises the synchronous chunk-collection path.
		req["stream_id"] = ""
	}
	return mustJSON(t, req)
}

// sessionHistoryWithPDF is the poisoned-session replay used by both
// integration tests.
func sessionHistoryWithPDF() []byte {
	return []byte(`{"model":"deepseek-v4.1-flash","max_tokens":64,"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"What is this document?"},{"type":"file","file":{"filename":"cw2.pdf","file_data":"data:application/pdf;base64,` + pdfBase64 + `"}}]},` +
		`{"role":"assistant","content":[{"type":"text","text":"A PDF about HCI."},` +
		`{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}]},` +
		`{"role":"user","content":[{"type":"text","text":"Now summarize it."},{"type":"file","file":{"file_id":"file-xyz"}}]}]}`)
}

// TestExecute_DropsFileBlocksAndReturns200 drives handleExecExecute end to end.
func TestExecute_DropsFileBlocksAndReturns200(t *testing.T) {
	up := newFakeUpstream(t)
	up.reject = codeBuddyReject
	withFakeEndpoint(t, up.server.URL)

	raw, err := handleExecExecute(executorRequest(t, sessionHistoryWithPDF(), false))
	if err != nil {
		t.Fatalf("handleExecExecute: %v", err)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Payload []byte `json:"Payload"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v (%s)", err, raw)
	}
	if !env.OK {
		t.Fatalf("executor returned an error: %+v", env.Error)
	}
	if up.handled != 1 {
		t.Fatalf("upstream calls = %d, want 1", up.handled)
	}
	sent := decodeUpstreamBody(t, up.bodies[0])
	assertNoRejectedPartTypes(t, sent)

	// The final completion must still be a normal chat.completion.
	var completion map[string]any
	if err := json.Unmarshal(env.Result.Payload, &completion); err != nil {
		t.Fatalf("completion is not JSON: %v (%s)", err, env.Result.Payload)
	}
	if completion["object"] != "chat.completion" {
		t.Fatalf("object = %#v", completion["object"])
	}
	choices, _ := completion["choices"].([]any)
	if len(choices) != 1 {
		t.Fatalf("choices = %#v", completion["choices"])
	}
	choice, _ := choices[0].(map[string]any)
	message, _ := choice["message"].(map[string]any)
	if message["content"] != "ok" {
		t.Fatalf("content = %#v", message["content"])
	}
}

// TestExecuteStream_DropsFileBlocksAndReturns200 drives handleExecStream.
func TestExecuteStream_DropsFileBlocksAndReturns200(t *testing.T) {
	up := newFakeUpstream(t)
	up.reject = codeBuddyReject
	withFakeEndpoint(t, up.server.URL)

	raw, err := handleExecStream(executorRequest(t, sessionHistoryWithPDF(), true))
	if err != nil {
		t.Fatalf("handleExecStream: %v", err)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Headers map[string][]string `json:"headers"`
			Chunks  []struct {
				Payload []byte `json:"Payload"`
			} `json:"chunks"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode envelope: %v (%s)", err, raw)
	}
	if !env.OK {
		t.Fatalf("stream executor returned an error: %+v", env.Error)
	}
	if up.handled != 1 {
		t.Fatalf("upstream calls = %d, want 1", up.handled)
	}
	sent := decodeUpstreamBody(t, up.bodies[0])
	assertNoRejectedPartTypes(t, sent)

	if len(env.Result.Chunks) == 0 {
		t.Fatal("no stream chunks returned")
	}
	var text strings.Builder
	for _, chunk := range env.Result.Chunks {
		payload := string(chunk.Payload)
		payload = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(payload), "data:"))
		var obj map[string]any
		if json.Unmarshal([]byte(payload), &obj) != nil {
			continue
		}
		choices, _ := obj["choices"].([]any)
		for _, c := range choices {
			choice, _ := c.(map[string]any)
			delta, _ := choice["delta"].(map[string]any)
			if s, ok := delta["content"].(string); ok {
				text.WriteString(s)
			}
		}
	}
	if text.String() != "ok" {
		t.Fatalf("streamed text = %q, want %q", text.String(), "ok")
	}
	if ct := env.Result.Headers["Content-Type"]; len(ct) == 0 || ct[0] != "text/event-stream" {
		t.Fatalf("headers = %#v", env.Result.Headers)
	}
}

// TestExecute_TextOnlyStillRewritesTemplate guards the pre-existing behaviour:
// clean requests still get the blocklist rewrite and never break.
func TestExecute_TextOnlyStillRewritesTemplate(t *testing.T) {
	up := newFakeUpstream(t)
	withFakeEndpoint(t, up.server.URL)

	body := []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"system","content":"You are Claude Code, Anthropic's official CLI for Claude."},{"role":"user","content":"hi"}]}`)
	if _, err := handleExecExecute(executorRequest(t, body, false)); err != nil {
		t.Fatalf("handleExecExecute: %v", err)
	}
	if !bytes.Contains(up.bodies[0], []byte("Anthropic's official CLI tool for Claude")) {
		t.Fatalf("blocked template was not rewritten: %s", up.bodies[0])
	}
}

// TestExecute_UpstreamRejectionStillSurfaces keeps the 4xx mapping intact: if
// something unsupported ever slips through, the plugin must report it.
func TestExecute_UpstreamRejectionStillSurfaces(t *testing.T) {
	up := newFakeUpstream(t)
	up.reject = func([]byte) string { return "file" }
	withFakeEndpoint(t, up.server.URL)

	_, err := handleExecExecute(executorRequest(t, []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}]}`), false))
	if err == nil {
		t.Fatal("expected the upstream 400 to surface")
	}
	status, ok := err.(*statusError)
	if !ok || status.StatusCode() != http.StatusBadRequest {
		t.Fatalf("err = %#v, want *statusError with 400", err)
	}
}
