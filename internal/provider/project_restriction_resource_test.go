package provider

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func TestProjectRestrictionSchema(t *testing.T) {
	ctx := context.Background()
	s := projectRestrictionSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, slices.Equal(replacedAttributes(s), []string{"project_id", "role_name"}))
	require(t, s.Attributes["user_email"].IsOptional() && !s.Attributes["user_email"].IsComputed())
	require(t, s.Attributes["role_name"].IsOptional() && !s.Attributes["role_name"].IsComputed())
}

func TestParseRestrictionID(t *testing.T) {
	p, id, err := parseRestrictionID("proj/42")
	require(t, err == nil && p == "proj" && id == 42)
	for _, bad := range []string{"", "proj", "proj/", "/4", "proj/x", "a/b/c"} {
		if _, _, err := parseRestrictionID(bad); err == nil {
			t.Errorf("parseRestrictionID(%q) accepted", bad)
		}
	}
}

func TestProjectRestrictionImportRejectsBadID(t *testing.T) {
	r := newProjectRestrictionResource("lyngbak").(resource.ResourceWithImportState)
	resp := &resource.ImportStateResponse{}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: "proj/abc"}, resp)
	require(t, resp.Diagnostics.HasError())
}
