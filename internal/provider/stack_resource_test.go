package provider

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

func TestNormalizeRepositoryURL(t *testing.T) {
	cases := map[string]string{
		"https://github.com/o/r":          "https://github.com/o/r",
		"https://github.com/o/r.git":      "https://github.com/o/r",
		"https://github.com/o/r/":         "https://github.com/o/r",
		"  https://github.com/o/r.git/  ": "https://github.com/o/r",
		"https://GitHub.com/o/r.git":      "https://github.com/o/r",
		"https://git.example.test/o/r":    "https://git.example.test/o/r",
	}
	for in, want := range cases {
		if got := normalizeRepositoryURL(in); got != want {
			t.Errorf("normalizeRepositoryURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGithubSlug(t *testing.T) {
	cases := map[string]string{
		"https://github.com/o/r":     "o/r",
		"https://github.com/o/r.git": "o/r",
		"https://github.com/o/r/":    "o/r",
		"https://git.example.test/o": "",
	}
	for in, want := range cases {
		if got := githubSlug(in); got != want {
			t.Errorf("githubSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStackSchema(t *testing.T) {
	ctx := context.Background()
	s := stackSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"resource_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	require(t, len(s.Attributes["repository_url"].(schema.StringAttribute).PlanModifiers) == 1)
	require(t, len(s.Attributes["credential_id"].(schema.StringAttribute).PlanModifiers) == 2)
	env := s.Attributes["env_var_overrides"].(schema.MapAttribute)
	require(t, env.Sensitive && env.Optional && !env.Computed)
	for _, name := range []string{"id", "name", "state", "services"} {
		require(t, s.Attributes[name].IsComputed() && !s.Attributes[name].IsOptional())
	}
}
