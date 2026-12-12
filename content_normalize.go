package main

// Content normalization for the CodeBuddy upstream.
//
// CodeBuddy's /v2/chat/completions parser only accepts OpenAI `text` and
// `image_url` content parts. Anything else is rejected with
//
//	HTTP 400 {"code":11101,"msg":"Parse message failed: unsupported content
//	          type at index N: file"}
//
// Anthropic clients (Claude Code) send documents as
// {"type":"document","source":{"type":"base64","media_type":"application/pdf"}}
// and CPA's Anthropic->OpenAI translator turns that into an OpenAI `file`
// part. Because Claude Code replays the whole conversation on every turn, one
// PDF block then poisons every later request in that session.
//
// normalizeMessageContent is the single boundary shared by executor.execute
// and executor.execute_stream. It rewrites every content block into the
// upstream allowlist:
//
//	text / untyped-with-text -> text (template sanitizer still applies)
//	image_url               -> kept, bare strings normalized to {"url": ...}
//	image / input_image     -> converted to image_url when a source is readable
//	file / input_file       -> decoded to text when it is textual, else placeholder
//	document                -> decoded when textual, else PDF placeholder
//	thinking                -> assistant: reasoning_content, else dropped
//	tool_result             -> flattened to text (tool_calls/role=tool untouched)
//	anything else           -> "[<type> block omitted]" placeholder
//
// The upstream never sees `file`, `document`, or an unknown content type.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginabi"
)

// contentNormalizationStats counts rewritten blocks by "<type>:<action>".
// It never stores block text, filenames, or credentials, so it is safe to log.
type contentNormalizationStats struct {
	blocks map[string]int
}

func (s *contentNormalizationStats) add(blockType, action string) {
	if s == nil {
		return
	}
	if strings.TrimSpace(blockType) == "" {
		blockType = "(none)"
	}
	if s.blocks == nil {
		s.blocks = map[string]int{}
	}
	s.blocks[blockType+":"+action]++
}

func (s *contentNormalizationStats) total() int {
	if s == nil {
		return 0
	}
	total := 0
	for _, n := range s.blocks {
		total += n
	}
	return total
}

// summary renders the counters deterministically for logs and tests.
func (s *contentNormalizationStats) summary() string {
	if s == nil || len(s.blocks) == 0 {
		return ""
	}
	keys := make([]string, 0, len(s.blocks))
	for k := range s.blocks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, s.blocks[k]))
	}
	return strings.Join(parts, ",")
}

// sanitizeRequestForUpstream rewrites blocked templates, forces the legacy hy3
// thinking level, and normalizes every message content block into the content
// types CodeBuddy accepts. The original payload is returned untouched when no
// rewrite is needed.
func sanitizeRequestForUpstream(payload []byte) ([]byte, contentNormalizationStats) {
	var stats contentNormalizationStats
	if len(payload) == 0 {
		return payload, stats
	}
	var obj map[string]any
	if json.Unmarshal(payload, &obj) != nil || obj == nil {
		return payload, stats
	}
	messages, _ := obj["messages"].([]any)
	changed := false
	for _, m := range messages {
		msg, ok := m.(map[string]any)
		if !ok {
			continue
		}
		if rewriteContentField(msg) {
			changed = true
		}
		if normalizeMessageContent(msg, &stats) {
			changed = true
		}
	}
	if forceMaxThinking(obj) {
		changed = true
	}
	if !changed {
		return payload, stats
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return payload, stats
	}
	return out, stats
}

// logContentNormalization reports one aggregate line per request. It only
// carries block type/action counters, never content, filenames, or tokens.
func logContentNormalization(stats contentNormalizationStats) {
	if stats.total() == 0 {
		return
	}
	body, err := json.Marshal(map[string]any{
		"level":   "info",
		"message": "workbuddy: rewrote unsupported content blocks for upstream",
		"fields": map[string]any{
			"action": "content_normalize",
			"blocks": stats.summary(),
			"count":  stats.total(),
		},
	})
	if err != nil {
		return
	}
	// Outside the CPA host (unit tests, standalone runs) this returns an error
	// that we intentionally ignore: logging must never fail a request.
	_, _ = hostCall(pluginabi.MethodHostLog, body)
}

// partResult is the outcome of normalizing one content block.
type partResult struct {
	part    any
	changed bool
	drop    bool
}

// normalizeMessageContent applies the upstream allowlist to one message's
// content array. String content stays a string (the template sanitizer already
// ran in rewriteContentField). Returns true when the message was modified.
func normalizeMessageContent(msg map[string]any, stats *contentNormalizationStats) bool {
	content, ok := msg["content"].([]any)
	if !ok || len(content) == 0 {
		return false
	}
	role, _ := msg["role"].(string)
	out := make([]any, 0, len(content))
	changed := false
	for _, raw := range content {
		result := normalizeContentPart(raw, msg, role, stats)
		if result.changed {
			changed = true
		}
		if result.drop {
			continue
		}
		out = append(out, result.part)
	}
	if !changed {
		return false
	}
	msg["content"] = out
	return true
}

func normalizeContentPart(raw any, msg map[string]any, role string, stats *contentNormalizationStats) partResult {
	switch v := raw.(type) {
	case string:
		// Some SDKs put bare strings inside the content array.
		return partResult{part: textPart(sanitizeBlockedTemplates(v)), changed: true}
	case map[string]any:
		return normalizeContentPartMap(v, msg, role, stats)
	default:
		stats.add("(non-object)", "placeholder")
		return partResult{part: textPart("[unsupported content block omitted]"), changed: true}
	}
}

func normalizeContentPartMap(part map[string]any, msg map[string]any, role string, stats *contentNormalizationStats) partResult {
	partType, _ := part["type"].(string)
	partType = strings.TrimSpace(partType)
	switch partType {
	case "text":
		text, ok := part["text"].(string)
		if !ok {
			stats.add("text", "placeholder")
			return partResult{part: textPart(""), changed: true}
		}
		if sanitized := sanitizeBlockedTemplates(text); sanitized != text {
			part["text"] = sanitized
			return partResult{part: part, changed: true}
		}
		return partResult{part: part}

	case "":
		// Compatibility shape: no type but a text payload.
		if text, ok := part["text"].(string); ok {
			part["type"] = "text"
			if sanitized := sanitizeBlockedTemplates(text); sanitized != text {
				part["text"] = sanitized
			}
			return partResult{part: part, changed: true}
		}
		if _, ok := part["image_url"]; ok {
			return normalizeImagePart(part, "image_url", stats)
		}
		stats.add("(untyped)", "placeholder")
		return partResult{part: textPart("[unsupported content block omitted]"), changed: true}

	case "image_url", "image", "input_image":
		return normalizeImagePart(part, partType, stats)

	case "file", "input_file":
		return normalizeFilePart(part, partType, stats)

	case "document":
		return normalizeDocumentPart(part, stats)

	case "thinking", "reasoning", "redacted_thinking":
		return normalizeThinkingPart(part, msg, role, stats)

	case "tool_result":
		return flattenToolResultPart(part, stats)

	default:
		// audio / input_audio / video / tool_use / any future type: the
		// upstream would reject the whole request, so degrade to text.
		stats.add(partType, "placeholder")
		return partResult{part: textPart(fmt.Sprintf("[%s block omitted]", partType)), changed: true}
	}
}

// textPart builds the only non-image shape the upstream accepts.
func textPart(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func normalizeImagePart(part map[string]any, partType string, stats *contentNormalizationStats) partResult {
	if imageURL, ok := imageURLValue(part["image_url"]); ok && imageURL != "" {
		if partType == "image_url" {
			if _, bare := part["image_url"].(string); bare {
				obj := map[string]any{"url": imageURL}
				if detail, ok := part["detail"].(string); ok && detail != "" {
					obj["detail"] = detail
				}
				part["image_url"] = obj
				return partResult{part: part, changed: true}
			}
			return partResult{part: part}
		}
		stats.add(partType, "image_url")
		return partResult{part: imageURLPart(imageURL, part["detail"]), changed: true}
	}
	if imageURL, ok := imageSourceURL(part); ok {
		stats.add(partType, "image_url")
		return partResult{part: imageURLPart(imageURL, part["detail"]), changed: true}
	}
	stats.add(partType, "placeholder")
	return partResult{
		part:    textPart(fmt.Sprintf("[image omitted: upstream does not support content type %q]", displayType(partType, "image"))),
		changed: true,
	}
}

func imageURLPart(imageURL string, detail any) map[string]any {
	obj := map[string]any{"url": imageURL}
	if d, ok := detail.(string); ok && d != "" {
		obj["detail"] = d
	}
	return map[string]any{"type": "image_url", "image_url": obj}
}

// imageURLValue reads an OpenAI image_url field that may be a bare string or
// the canonical {"url": ...} object.
func imageURLValue(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case map[string]any:
		url, _ := x["url"].(string)
		return url, true
	}
	return "", false
}

// imageSourceURL converts Anthropic-style image sources into a data/http URL.
func imageSourceURL(part map[string]any) (string, bool) {
	if raw, ok := part["url"].(string); ok && raw != "" {
		return raw, true
	}
	source, _ := part["source"].(map[string]any)
	if source == nil {
		return "", false
	}
	switch strings.TrimSpace(stringField(source, "type")) {
	case "base64":
		data := stringField(source, "data")
		if data == "" {
			return "", false
		}
		mediaType := stringField(source, "media_type")
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		return "data:" + mediaType + ";base64," + data, true
	case "url":
		if raw := stringField(source, "url"); raw != "" {
			return raw, true
		}
	}
	return "", false
}

func normalizeFilePart(part map[string]any, partType string, stats *contentNormalizationStats) partResult {
	file, _ := part["file"].(map[string]any)
	fileData := firstNonEmpty(stringField(part, "file_data"), stringField(file, "file_data"))
	fileName := firstNonEmpty(stringField(part, "filename"), stringField(file, "filename"))
	fileID := firstNonEmpty(stringField(part, "file_id"), stringField(file, "file_id"))
	mediaType := firstNonEmpty(
		stringField(part, "media_type"),
		stringField(file, "media_type"),
		mediaTypeFromDataURL(fileData),
	)
	// Textual attachments become real text; PDFs and opaque ids degrade to a
	// placeholder that tells the model the document was omitted.
	if decoded, ok := textualPayload(fileData); ok {
		stats.add(partType, "text")
		return partResult{part: textPart(sanitizeBlockedTemplates(decoded)), changed: true}
	}
	stats.add(partType, "placeholder")
	return partResult{
		part:    textPart(documentOmittedPlaceholder(partType, mediaType, fileName, fileID)),
		changed: true,
	}
}

func normalizeDocumentPart(part map[string]any, stats *contentNormalizationStats) partResult {
	source, _ := part["source"].(map[string]any)
	title := firstNonEmpty(stringField(part, "title"), stringField(part, "filename"))
	mediaType := firstNonEmpty(stringField(source, "media_type"), stringField(part, "media_type"))
	switch strings.TrimSpace(stringField(source, "type")) {
	case "text":
		if text := stringField(source, "data"); text != "" {
			stats.add("document", "text")
			return partResult{part: textPart(sanitizeBlockedTemplates(text)), changed: true}
		}
	case "base64":
		data := stringField(source, "data")
		if data != "" && isTextualMediaType(mediaType) {
			if raw, err := decodeBase64Any(data); err == nil {
				stats.add("document", "text")
				return partResult{part: textPart(sanitizeBlockedTemplates(string(raw))), changed: true}
			}
		}
	}
	// application/pdf (and unreadable sources) must never reach the upstream
	// as a document/file part: CodeBuddy answers 11101 and the client retries.
	stats.add("document", "placeholder")
	return partResult{
		part:    textPart(documentOmittedPlaceholder("document", mediaType, title, "")),
		changed: true,
	}
}

// normalizeThinkingPart keeps assistant reasoning out of the visible content
// array while preserving it in the OpenAI reasoning_content field.
func normalizeThinkingPart(part map[string]any, msg map[string]any, role string, stats *contentNormalizationStats) partResult {
	if strings.EqualFold(strings.TrimSpace(role), "assistant") {
		text := firstNonEmpty(
			stringField(part, "thinking"),
			stringField(part, "text"),
			stringField(part, "reasoning"),
			stringField(part, "reasoning_content"),
		)
		if strings.TrimSpace(text) != "" {
			appendReasoningContent(msg, text)
			stats.add("thinking", "reasoning_content")
		} else {
			stats.add("thinking", "dropped")
		}
		return partResult{drop: true, changed: true}
	}
	// Thinking blocks in user/system turns are never valid input.
	stats.add("thinking", "dropped")
	return partResult{drop: true, changed: true}
}

func appendReasoningContent(msg map[string]any, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	existing, _ := msg["reasoning_content"].(string)
	if strings.TrimSpace(existing) == "" {
		msg["reasoning_content"] = text
		return
	}
	msg["reasoning_content"] = existing + "\n\n" + text
}

// flattenToolResultPart handles Anthropic-style tool_result blocks that were
// not translated by the host; the upstream has no such content type.
func flattenToolResultPart(part map[string]any, stats *contentNormalizationStats) partResult {
	text := flattenContentText(part["content"])
	if strings.TrimSpace(text) == "" {
		stats.add("tool_result", "placeholder")
		return partResult{part: textPart("[tool_result block omitted]"), changed: true}
	}
	stats.add("tool_result", "text")
	return partResult{part: textPart(sanitizeBlockedTemplates(text)), changed: true}
}

func flattenContentText(raw any) string {
	switch v := raw.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			switch x := item.(type) {
			case string:
				parts = append(parts, x)
			case map[string]any:
				if text := firstNonEmpty(stringField(x, "text"), stringField(x, "content")); text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// documentOmittedPlaceholder is the degrade message. It names the rejected
// media type (or block type) and, when known, the filename / file id, so the
// model knows the document was dropped instead of inventing its contents.
func documentOmittedPlaceholder(blockType, mediaType, fileName, fileID string) string {
	kind := strings.TrimSpace(mediaType)
	if kind == "" {
		kind = displayType(blockType, "file")
	}
	details := make([]string, 0, 2)
	if fileName != "" {
		details = append(details, fmt.Sprintf("filename=%q", truncate(fileName, 120)))
	}
	if fileID != "" {
		details = append(details, fmt.Sprintf("file_id=%q", truncate(fileID, 80)))
	}
	suffix := ""
	if len(details) > 0 {
		suffix = " (" + strings.Join(details, ", ") + ")"
	}
	return fmt.Sprintf("[document omitted: upstream does not support content type %q%s]", kind, suffix)
}

func displayType(blockType, fallback string) string {
	if strings.TrimSpace(blockType) == "" {
		return fallback
	}
	return blockType
}

// textualPayload decodes a data: URL whose media type is textual. Binary
// payloads (application/pdf, images, ...) return false.
func textualPayload(data string) (string, bool) {
	if data == "" || !strings.HasPrefix(data, "data:") {
		return "", false
	}
	header, payload, found := strings.Cut(data, ",")
	if !found {
		return "", false
	}
	mediaType := strings.TrimPrefix(header, "data:")
	isBase64 := false
	if idx := strings.LastIndex(mediaType, ";"); idx >= 0 {
		if strings.EqualFold(strings.TrimSpace(mediaType[idx+1:]), "base64") {
			isBase64 = true
			mediaType = mediaType[:idx]
		}
	}
	mediaType = strings.TrimSpace(strings.SplitN(mediaType, ";", 2)[0])
	if !isTextualMediaType(mediaType) {
		return "", false
	}
	if isBase64 {
		raw, err := decodeBase64Any(payload)
		if err != nil {
			return "", false
		}
		return string(raw), true
	}
	decoded, err := url.PathUnescape(payload)
	if err != nil {
		return payload, true
	}
	return decoded, true
}

func mediaTypeFromDataURL(data string) string {
	if !strings.HasPrefix(data, "data:") {
		return ""
	}
	header, _, found := strings.Cut(data, ",")
	if !found {
		return ""
	}
	mediaType := strings.TrimPrefix(header, "data:")
	if idx := strings.IndexByte(mediaType, ';'); idx >= 0 {
		mediaType = mediaType[:idx]
	}
	return strings.TrimSpace(mediaType)
}

// isTextualMediaType reports whether a media type can be safely sent as text.
func isTextualMediaType(mediaType string) bool {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if mt == "" {
		return false
	}
	if idx := strings.IndexByte(mt, ';'); idx >= 0 {
		mt = strings.TrimSpace(mt[:idx])
	}
	switch {
	case strings.HasPrefix(mt, "text/"), strings.HasPrefix(mt, "message/"):
		return true
	case strings.HasSuffix(mt, "+json"), strings.HasSuffix(mt, "+xml"), strings.HasSuffix(mt, "+yaml"):
		return true
	}
	switch mt {
	case "application/json",
		"application/ld+json",
		"application/xml",
		"application/xhtml+xml",
		"application/yaml",
		"application/x-yaml",
		"application/toml",
		"application/csv",
		"application/sql",
		"application/graphql",
		"application/javascript",
		"application/ecmascript",
		"application/x-ndjson",
		"application/x-sh":
		return true
	}
	return false
}

// decodeBase64Any tolerates padded/unpadded and standard/URL-safe alphabets
// plus embedded whitespace (line-wrapped PDFs and text files).
func decodeBase64Any(data string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		switch r {
		case '\r', '\n', '\t', ' ':
			return -1
		}
		return r
	}, data)
	if clean == "" {
		return nil, base64.CorruptInputError(0)
	}
	encodings := []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding,
		base64.URLEncoding, base64.RawURLEncoding,
	}
	var firstErr error
	for _, enc := range encodings {
		raw, err := enc.DecodeString(clean)
		if err == nil {
			return raw, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return nil, firstErr
}

func stringField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}
