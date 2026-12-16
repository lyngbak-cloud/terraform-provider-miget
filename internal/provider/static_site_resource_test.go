package provider

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

func TestStaticSiteSchema(t *testing.T) {
	ctx := context.Background()
	s := staticSiteSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"name"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	env := s.Attributes["build_env"].(schema.MapAttribute)
	require(t, env.Sensitive && env.Optional && !env.Computed)
	require(t, len(env.PlanModifiers) == 0)
	deployment := s.Attributes["deployment"].(schema.SingleNestedAttribute)
	require(t, deployment.Required)
	source := deployment.Attributes["source_type"].(schema.StringAttribute)
	require(t, source.Required && len(source.PlanModifiers) == 1)
}

func TestStaticSiteDomainSchema(t *testing.T) {
	ctx := context.Background()
	s := staticSiteDomainSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	got := replacedAttributes(s)
	want := []string{"name", "static_site_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
}

func TestStaticSourceAttributesCoverDeployment(t *testing.T) {
	known := staticDeploymentAttributes()
	for source, names := range staticSourceAttributes {
		for _, n := range names {
			if _, ok := known[n]; !ok {
				t.Errorf("%s allows unknown attribute %s", source, n)
			}
		}
	}
	for _, s := range staticSourceTypes {
		if _, ok := staticSourceAttributes[s]; !ok {
			t.Errorf("source %s has no allowlist", s)
		}
	}
}
