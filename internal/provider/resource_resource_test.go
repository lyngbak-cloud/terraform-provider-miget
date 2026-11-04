package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func checkResourceDescriptions(t *testing.T, prefix string, attrs map[string]schema.Attribute) {
	t.Helper()
	for name, a := range attrs {
		if a.GetMarkdownDescription() == "" {
			t.Errorf("%s%s has no MarkdownDescription", prefix, name)
		}
		if n, ok := a.(schema.ListNestedAttribute); ok {
			checkResourceDescriptions(t, prefix+name+".", n.NestedObject.Attributes)
		}
		if n, ok := a.(schema.SingleNestedAttribute); ok {
			checkResourceDescriptions(t, prefix+name+".", n.Attributes)
		}
	}
}

func TestResourceSchema(t *testing.T) {
	ctx := context.Background()
	s := resourceSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	region, ok := s.Attributes["region_code"].(schema.StringAttribute)
	if !ok {
		t.Fatal("region_code is not a string attribute")
	}
	want := stringplanmodifier.RequiresReplace()
	found := false
	for _, m := range region.PlanModifiers {
		if m.Description(ctx) == want.Description(ctx) {
			found = true
		}
	}
	require(t, found)
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
}

func TestResourceFromAPI(t *testing.T) {
	r := &lyngbak.Resource{
		UUID: "r1", Name: "n", State: "active", RegionCode: "eu-east-1",
		Plan:                lyngbak.Plan{CodeName: "p"},
		Labels:              []string{"a", "b"},
		ComponentQuantities: []lyngbak.ComponentQuantity{{CodeName: "x", Quantity: 1}, {CodeName: "y", Quantity: 2}},
		TotalRAMSize:        512, TotalCPUSize: 0.5, TotalDiskSize: 1,
	}
	ctx := context.Background()

	var m resourceModel
	m.Labels = types.SetNull(types.StringType)
	m.Components = types.ListNull(componentObjectType)
	resourceFromAPI(ctx, &m, r, false)
	require(t, m.ID.ValueString() == "r1")
	require(t, m.PlanCodeName.ValueString() == "p")
	require(t, m.TotalRAMSize.ValueFloat64() == 512)
	require(t, m.Labels.IsNull())
	require(t, m.Components.IsNull())

	m.Labels = types.SetValueMust(types.StringType, nil)
	prior, _ := types.ListValueFrom(ctx, componentObjectType, []resourceComponentModel{
		{CodeName: types.StringValue("y"), Quantity: types.Int64Value(2)},
	})
	m.Components = prior
	resourceFromAPI(ctx, &m, r, false)
	require(t, len(m.Labels.Elements()) == 2)
	var comps []resourceComponentModel
	m.Components.ElementsAs(ctx, &comps, false)
	require(t, len(comps) == 2 && comps[0].CodeName.ValueString() == "y" && comps[1].CodeName.ValueString() == "x")

	var imp resourceModel
	imp.Labels = types.SetNull(types.StringType)
	imp.Components = types.ListNull(componentObjectType)
	resourceFromAPI(ctx, &imp, r, true)
	require(t, len(imp.Labels.Elements()) == 2)
	require(t, len(imp.Components.Elements()) == 2)

	empty := &lyngbak.Resource{UUID: "r2"}
	var imp2 resourceModel
	imp2.Labels = types.SetNull(types.StringType)
	imp2.Components = types.ListNull(componentObjectType)
	resourceFromAPI(ctx, &imp2, empty, true)
	require(t, imp2.Labels.IsNull())
	require(t, imp2.Components.IsNull())
}
