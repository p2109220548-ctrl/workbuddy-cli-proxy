package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"
)

func TestModelThinkingSelection(t *testing.T) {
	t.Parallel()

	auth := &storedAuth{
		Prefix: "wb",
		ModelAliases: []modelAlias{
			{Name: "deepseek-v4.1-flash", Alias: "flash"},
		},
	}
	cases := []struct {
		name       string
		hostModel  string
		payload    string
		original   string
		auth       *storedAuth
		wantModel  string
		wantEffort string
		invalid    bool
	}{
		{
			name:      "suffix takes priority over body",
			hostModel: "deepseek-v4.1-flash(max)",
			payload:   `{"model":"deepseek-v4.1-flash","reasoning_effort":"none","stream":true}`,
			wantModel: "deepseek-v4.1-flash", wantEffort: "max",
		},
		{
			name:       "MiniMax M4 forwards selected Max effort",
			hostModel:  "minimax-m4(max)",
			payload:    `{"model":"minimax-m4","reasoning_effort":"high","stream":true}`,
			wantModel:  "minimax-m4",
			wantEffort: "max",
		},
		{
			name:       "Kimi K3.2 Flash forwards Extra High effort",
			hostModel:  "kimi-k3.2-flash(xhigh)",
			payload:    `{"model":"kimi-k3.2-flash","reasoning_effort":"high","stream":true}`,
			wantModel:  "kimi-k3.2-flash",
			wantEffort: "xhigh",
		},
		{
			name:      "Kimi K3.2 Flash rejects disabled reasoning",
			hostModel: "kimi-k3.2-flash(none)",
			payload:   `{"model":"kimi-k3.2-flash","stream":true}`,
			invalid:   true,
		},
		{
			name:      "use original model after host translation",
			hostModel: "deepseek-v4.1-flash",
			payload:   `{"model":"deepseek-v4.1-flash","stream":true}`,
			original:  `{"model":"wb/flash\u0028none\u0029"}`,
			auth:      auth, wantModel: "deepseek-v4.1-flash", wantEffort: "none",
		},
		{
			name:    "resolve alias before checking supported levels",
			payload: `{"model":"wb/flash( HIGH )","stream":true}`,
			auth:    auth, wantModel: "deepseek-v4.1-flash", wantEffort: "high",
		},
		{
			name:      "keep existing body setting",
			hostModel: "glm-5.2",
			payload:   `{"model":"glm-5.2","reasoning_effort":"xhigh","stream":true}`,
			wantModel: "glm-5.2", wantEffort: "xhigh",
		},
		{
			name:      "do not override upstream defaults",
			hostModel: "glm-5.3",
			payload:   `{"model":"glm-5.3","stream":true}`,
			wantModel: "glm-5.3",
		},
		{
			name:      "reject unavailable named setting",
			hostModel: "glm-5.3-flash(none)",
			payload:   `{"model":"glm-5.3-flash","stream":true}`, invalid: true,
		},
		{
			name:      "unprofiled custom model retains legacy behavior",
			hostModel: "custom-model(v2)",
			payload:   `{"model":"custom-model(v2)","reasoning_effort":"medium","stream":true}`,
			wantModel: "custom-model(v2)", wantEffort: "medium",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := rewriteModelForUpstream([]byte(tc.payload), tc.hostModel, []byte(tc.original), tc.auth)
			if tc.invalid {
				var status *statusError
				if !errors.As(err, &status) || status.HTTPStatus != http.StatusBadRequest {
					t.Fatalf("expected HTTP 400, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Model  string `json:"model"`
				Effort string `json:"reasoning_effort"`
				Stream bool   `json:"stream"`
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if got.Model != tc.wantModel || got.Effort != tc.wantEffort || !got.Stream {
				t.Fatalf("got model=%q effort=%q stream=%t, want model=%q effort=%q stream=true", got.Model, got.Effort, got.Stream, tc.wantModel, tc.wantEffort)
			}
		})
	}
}

func TestWorkBuddyCatalogAdvertisesVerifiedChoices(t *testing.T) {
	t.Parallel()

	models := wbModels()
	ids := make(map[string]bool, len(models))
	var deepSeekSeen bool
	for _, model := range models {
		if ids[model.ID] {
			t.Fatalf("duplicate model %q", model.ID)
		}
		ids[model.ID] = true
		if model.ID == "deepseek-v4.1-flash" {
			deepSeekSeen = model.Thinking != nil && model.Thinking.ZeroAllowed &&
				slices.Equal(model.Thinking.Levels, []string{"low", "high", "max"}) &&
				slices.Contains(model.SupportedParameters, "reasoning_effort")
		}
		if model.ID == "minimax-m3.1-flash" && (model.Thinking == nil || model.Thinking.ZeroAllowed ||
			!slices.Equal(model.Thinking.Levels, []string{"low", "medium", "high", "xhigh", "max"})) {
			t.Fatal("MiniMax M3.1 Flash thinking choices are incomplete")
		}
		if model.ID == "minimax-m4" && (model.ContextLength != 1000000 || model.Thinking == nil ||
			model.Thinking.ZeroAllowed || !slices.Equal(model.Thinking.Levels, []string{"high", "max"})) {
			t.Fatal("MiniMax M4 context length or thinking choices differ from the catalog")
		}
		if model.ID == "kimi-k3.2-flash" && (model.ContextLength != 1000000 || model.Thinking == nil ||
			model.Thinking.ZeroAllowed || !slices.Equal(model.Thinking.Levels, []string{"low", "medium", "high", "xhigh", "max"})) {
			t.Fatal("Kimi K3.2 Flash context length or thinking choices differ from the catalog")
		}
		if model.ID == "glm-5.3-flash" && (model.Thinking == nil || model.Thinking.ZeroAllowed) {
			t.Fatal("GLM-5.3 Flash must advertise only supported named levels")
		}
	}
	if !deepSeekSeen || !ids["minimax-m2.7"] || !ids["minimax-m3.1-flash"] || !ids["minimax-m4"] || !ids["kimi-k3.2-flash"] || !ids["hy3-preview-agent"] {
		t.Fatal("verified thinking profile, new model, or legacy ID missing")
	}
}
