package provider

import (
	"context"
	"slices"
	"testing"
)

func TestAppPreviewEnvironmentsSchema(t *testing.T) {
	ctx := context.Background()
	s := appPreviewEnvironmentsSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, slices.Equal(replacedAttributes(s), []string{"app_id"}))
	for _, name := range []string{"enabled", "resource_mode", "trigger_mode", "trigger_filter", "retention_mode", "comment_on_github", "clone_variables", "inactivity_days"} {
		require(t, s.Attributes[name].IsOptional() && s.Attributes[name].IsComputed())
	}
	for _, name := range []string{"resource_id", "project_id", "trigger_label", "branch_pattern", "pr_name_pattern"} {
		require(t, s.Attributes[name].IsOptional() && !s.Attributes[name].IsComputed())
	}
}

func TestCloneFlag(t *testing.T) {
	require(t, cloneFlag(nil, "clone_variables"))
	require(t, cloneFlag(map[string]any{"clone_variables": true}, "clone_variables"))
	require(t, !cloneFlag(map[string]any{"clone_variables": false}, "clone_variables"))
	require(t, cloneFlag(map[string]any{"addons": map[string]any{}}, "clone_security"))
}
