package provider

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
)

func replaceAttrs(t *testing.T, s schema.Schema) []string {
	t.Helper()
	ctx := context.Background()
	wantString := stringplanmodifier.RequiresReplace().Description(ctx)
	wantBool := boolplanmodifier.RequiresReplace().Description(ctx)
	var out []string
	for name, a := range s.Attributes {
		switch v := a.(type) {
		case schema.StringAttribute:
			for _, m := range v.PlanModifiers {
				if m.Description(ctx) == wantString {
					out = append(out, name)
				}
			}
		case schema.BoolAttribute:
			for _, m := range v.PlanModifiers {
				if m.Description(ctx) == wantBool {
					out = append(out, name)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestProjectChildSchemas(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		schema  schema.Schema
		sens    string
		replace []string
		res     resource.ResourceWithImportState
	}{
		{"env_var", projectEnvVarSchema(), "value", []string{"key", "project_id"}, newProjectEnvVarResource("lyngbak").(resource.ResourceWithImportState)},
		{"secret_file", projectSecretFileSchema(), "text", []string{"filename", "project_id"}, newProjectSecretFileResource("lyngbak").(resource.ResourceWithImportState)},
		{"resource_assignment", projectResourceAssignmentSchema(), "", []string{"project_id", "resource_id", "with_hosting_projects"}, newProjectResourceAssignmentResource("lyngbak").(resource.ResourceWithImportState)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if diags := c.schema.ValidateImplementation(ctx); diags.HasError() {
				t.Fatal(diags)
			}
			checkResourceDescriptions(t, "", c.schema.Attributes)
			if c.sens != "" {
				a, ok := c.schema.Attributes[c.sens].(schema.StringAttribute)
				require(t, ok && a.Sensitive)
			}
			if got := replaceAttrs(t, c.schema); !reflect.DeepEqual(got, c.replace) {
				t.Fatalf("RequiresReplace attributes = %v, want %v", got, c.replace)
			}
			resp := &resource.ImportStateResponse{}
			c.res.ImportState(ctx, resource.ImportStateRequest{ID: "p"}, resp)
			require(t, resp.Diagnostics.HasError())
		})
	}
}
