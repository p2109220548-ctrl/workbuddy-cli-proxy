package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
)

type thinkingProfile struct {
	levels     []string
	canDisable bool
}

var workBuddyThinkingProfiles = map[string]thinkingProfile{
	"deepseek-v4.1-flash": {levels: []string{"low", "high", "max"}, canDisable: true},
	"glm-5.3":             {levels: []string{"low", "high", "max"}},
	"glm-5.3-flash":       {levels: []string{"low", "high", "max"}},
	"glm-5.2":             {levels: []string{"high", "xhigh"}},
	"kimi-k2.8-preview":   {levels: []string{"low", "high", "max"}},
	"kimi-k3.2-flash":     {levels: []string{"low", "medium", "high", "xhigh", "max"}},
	"minimax-m3.1-flash":  {levels: []string{"low", "medium", "high", "xhigh", "max"}},
	"minimax-m4":          {levels: []string{"high", "max"}},
}

func modelThinkingSupport(model string) *pluginapi.ThinkingSupport {
	profile, ok := workBuddyThinkingProfiles[model]
	if !ok {
		return nil
	}
	return &pluginapi.ThinkingSupport{
		Levels:      slices.Clone(profile.levels),
		ZeroAllowed: profile.canDisable,
	}
}

// splitThinkingSuffix reads the CPA model(level) syntax.
func splitThinkingSuffix(model string) (base, effort string) {
	model = strings.TrimSpace(model)
	start := strings.LastIndexByte(model, '(')
	if start <= 0 || !strings.HasSuffix(model, ")") {
		return model, ""
	}
	base = strings.TrimSpace(model[:start])
	effort = strings.ToLower(strings.TrimSpace(model[start+1 : len(model)-1]))
	if base == "" || effort == "" {
		return model, ""
	}
	return base, effort
}

func originalThinkingSuffix(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var original struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(raw, &original) != nil {
		return ""
	}
	_, choice := splitThinkingSuffix(original.Model)
	return choice
}

// applyThinkingSuffix resolves the base model before applying a named effort.
// The host model may contain a suffix set by an alias. CPA may also leave the
// original client suffix only in the untranslated request.
func applyThinkingSuffix(obj map[string]any, hostModel, payloadModel string, original []byte, sa *storedAuth) (string, bool, error) {
	hostBase, hostEffort := splitThinkingSuffix(hostModel)
	payloadBase, payloadEffort := splitThinkingSuffix(payloadModel)
	model := resolveUpstreamModel(hostBase, payloadBase, sa)
	profile, exists := workBuddyThinkingProfiles[model]
	if !exists {
		return resolveUpstreamModel(hostModel, payloadModel, sa), false, nil
	}

	effort := hostEffort
	if effort == "" {
		effort = payloadEffort
	}
	if effort == "" {
		effort = originalThinkingSuffix(original)
	}
	if effort == "" {
		return model, false, nil
	}

	if !(effort == "none" && profile.canDisable) && !slices.Contains(profile.levels, effort) {
		return "", false, &statusError{
			Message:    fmt.Sprintf("model %s does not support reasoning effort %q", model, effort),
			Code:       "unsupported_reasoning_effort",
			HTTPStatus: http.StatusBadRequest,
		}
	}
	if obj["reasoning_effort"] == effort {
		return model, false, nil
	}
	obj["reasoning_effort"] = effort
	return model, true, nil
}
