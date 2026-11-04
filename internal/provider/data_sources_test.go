package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func checkDescriptions(t *testing.T, prefix string, attrs map[string]schema.Attribute) {
	t.Helper()
	for name, a := range attrs {
		if a.GetMarkdownDescription() == "" {
			t.Errorf("%s%s has no MarkdownDescription", prefix, name)
		}
		if n, ok := a.(schema.ListNestedAttribute); ok {
			checkDescriptions(t, prefix+name+".", n.NestedObject.Attributes)
		}
	}
}

func TestDataSourceSchemas(t *testing.T) {
	ctx := context.Background()
	sources := map[string]datasource.DataSource{
		"regions":         newRegionsDataSource("lyngbak"),
		"plans":           newPlansDataSource("lyngbak"),
		"components":      newComponentsDataSource("lyngbak"),
		"git_credentials": newGitCredentialsDataSource("lyngbak"),
	}
	for name, ds := range sources {
		var resp datasource.SchemaResponse
		ds.Schema(ctx, datasource.SchemaRequest{}, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatalf("%s: %v", name, resp.Diagnostics)
		}
		if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
			t.Fatalf("%s: %v", name, diags)
		}
		if _, ok := resp.Schema.Attributes["id"]; !ok {
			t.Errorf("%s: missing id", name)
		}
		if _, ok := resp.Schema.Attributes[name]; !ok {
			t.Errorf("%s: missing list attribute", name)
		}
		checkDescriptions(t, name+".", resp.Schema.Attributes)
	}
}

func TestPlansFromAPI(t *testing.T) {
	got := plansFromAPI([]lyngbak.Plan{{CodeName: "miget_hobby_0", RAMSize: 268435456, CPUSize: 0.1}})
	require(t, len(got) == 1)
	require(t, got[0].CodeName.ValueString() == "miget_hobby_0")
	require(t, got[0].RAMSize.ValueFloat64() == 268435456)
	require(t, got[0].CPUSize.ValueFloat64() == 0.1)
}
