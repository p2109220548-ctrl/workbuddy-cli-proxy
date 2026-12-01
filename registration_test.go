package main

import (
	"encoding/json"
	"os"
	"testing"
)

// TestRegistrationRepositoryMatchesRegistry keeps the runtime plugin metadata in
// sync with the published store entry, so CPA reports the repository users can
// actually install from.
func TestRegistrationRepositoryMatchesRegistry(t *testing.T) {
	t.Parallel()

	raw, err := os.ReadFile("registry.json")
	if err != nil {
		t.Fatalf("read registry.json: %v", err)
	}

	var registry struct {
		Plugins []struct {
			ID         string `json:"id"`
			Repository string `json:"repository"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &registry); err != nil {
		t.Fatalf("decode registry.json: %v", err)
	}

	var want string
	var found bool
	for _, p := range registry.Plugins {
		if p.ID == providerName {
			want, found = p.Repository, true
			break
		}
	}
	if !found {
		t.Fatalf("registry.json has no plugin entry with id %q", providerName)
	}
	if want == "" {
		t.Fatalf("registry.json %q entry has empty repository", providerName)
	}

	if got := wbRegistration().Metadata.GitHubRepository; got != want {
		t.Fatalf("wbRegistration GitHubRepository = %q, registry.json repository = %q", got, want)
	}
}
