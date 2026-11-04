package provider

import (
	"context"
	"math/big"
	"sort"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestAppSchema(t *testing.T) {
	ctx := context.Background()
	s := appSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	var replace []string
	for name, a := range s.Attributes {
		switch v := a.(type) {
		case schema.StringAttribute:
			want := stringplanmodifier.RequiresReplace().Description(ctx)
			for _, m := range v.PlanModifiers {
				if m.Description(ctx) == want {
					replace = append(replace, name)
				}
			}
		case schema.BoolAttribute:
			want := boolplanmodifier.RequiresReplace().Description(ctx)
			for _, m := range v.PlanModifiers {
				if m.Description(ctx) == want {
					replace = append(replace, name)
				}
			}
		case schema.Float64Attribute:
			want := float64planmodifier.RequiresReplace().Description(ctx)
			for _, m := range v.PlanModifiers {
				if m.Description(ctx) == want {
					replace = append(replace, name)
				}
			}
		}
	}
	sort.Strings(replace)
	require(t, len(replace) == 2 && replace[0] == "resource_id" && replace[1] == "service_name")
}

func TestAppFromAPI(t *testing.T) {
	ctx := context.Background()
	var m appModel
	diags := appFromAPI(ctx, &lyngbak.App{
		UUID: "a1", ServiceName: "web", Name: "web-ab12c", Label: "Web", State: "stopped",
		ProjectID: "p1", ResourceID: "r1", Builder: "auto", RAMSize: 128, CPUSize: 0.1,
		Region: lyngbak.Region{Code: "eu-east-1"}, PublicURL: lyngbak.Ptr("https://web-ab12c.example"),
	}, &m)
	require(t, !diags.HasError())
	require(t, m.ID.ValueString() == "a1")
	require(t, m.ServiceName.ValueString() == "web")
	require(t, m.Name.ValueString() == "web-ab12c")
	require(t, m.Running.Equal(types.BoolValue(false)))
	require(t, m.RAMSize.ValueFloat64() == 128)
	require(t, m.CPUSize.ValueFloat64() == 0.1)
	require(t, m.RegionCode.ValueString() == "eu-east-1")
	require(t, m.InternalURL.IsNull())
	require(t, m.PublicURL.ValueString() == "https://web-ab12c.example")
	require(t, m.WaitForRunning.Equal(types.BoolValue(false)))

	for state, running := range map[string]bool{"stop_scheduled": false, "assigned": true, "started": true, "deploying": true} {
		var r appModel
		appFromAPI(ctx, &lyngbak.App{State: state}, &r)
		require(t, r.Running.ValueBool() == running)
	}

	keep := appModel{WaitForRunning: types.BoolValue(true)}
	appFromAPI(ctx, &lyngbak.App{State: "started"}, &keep)
	require(t, keep.WaitForRunning.ValueBool())
}

func TestAppCreateRequest(t *testing.T) {
	m := appModel{
		ServiceName: types.StringValue("web"), Label: types.StringValue("Web"),
		ProjectID: types.StringValue("p1"), ResourceID: types.StringValue("r1"),
		Builder: types.StringValue("auto"), RAMSize: types.Float64Value(128),
		CPUSize: types.Float64Unknown(), PrivateAccess: types.BoolUnknown(),
	}
	req, diags := appCreateRequest(context.Background(), m)
	require(t, !diags.HasError())
	require(t, req.Name == "web" && req.Label == "Web" && req.ProjectID == "p1" && req.ResourceID == "r1" && req.Builder == "auto")
	require(t, req.DeploymentMethod == "git_push")
	require(t, req.RAMSize != nil && *req.RAMSize == 128)
	require(t, req.CPUSize == nil && req.PrivateAccess == nil)
}

func TestAppUpdateRequest(t *testing.T) {
	state := appModel{
		Label: types.StringValue("a"), ProjectID: types.StringValue("p1"), Builder: types.StringValue("auto"),
		RAMSize: types.Float64Value(128), CPUSize: types.Float64Value(0.1),
		PrivateAccess: types.BoolValue(false), ManageDNSRecords: types.BoolValue(false), Maintenance: types.BoolValue(false),
	}
	require(t, *appUpdateRequest(state, state) == lyngbak.UpdateAppRequest{})

	precise, _, _ := big.ParseFloat("0.1", 10, 512, big.ToNearestEven)
	fromConfig, err := types.Float64Type.ValueFromTerraform(context.Background(), tftypes.NewValue(tftypes.Number, precise))
	require(t, err == nil)
	sameCPU := state
	sameCPU.CPUSize = fromConfig.(types.Float64)
	require(t, *appUpdateRequest(sameCPU, state) == lyngbak.UpdateAppRequest{})

	plan := state
	plan.Label = types.StringValue("b")
	plan.RAMSize = types.Float64Value(256)
	plan.Maintenance = types.BoolValue(true)
	plan.CPUSize = types.Float64Unknown()
	got := appUpdateRequest(plan, state)
	require(t, got.Label == "b")
	require(t, got.RAMSize != nil && *got.RAMSize == 256)
	require(t, got.Maintenance != nil && *got.Maintenance)
	require(t, got.ProjectID == "" && got.Builder == "")
	require(t, got.CPUSize == nil && got.PrivateAccess == nil && got.ManageDNSRecords == nil)

	plan = state
	plan.ProjectID = types.StringValue("p2")
	plan.Builder = types.StringValue("dockerfile")
	plan.PrivateAccess = types.BoolValue(true)
	plan.ManageDNSRecords = types.BoolValue(true)
	plan.CPUSize = types.Float64Value(0.5)
	got = appUpdateRequest(plan, state)
	require(t, got.ProjectID == "p2" && got.Builder == "dockerfile" && got.Label == "")
	require(t, got.PrivateAccess != nil && *got.PrivateAccess)
	require(t, got.ManageDNSRecords != nil && *got.ManageDNSRecords)
	require(t, got.CPUSize != nil && *got.CPUSize == 0.5)
	require(t, got.RAMSize == nil && got.Maintenance == nil)
}

func TestAppDataSourceSchema(t *testing.T) {
	ctx := context.Background()
	var resp datasource.SchemaResponse
	newAppDataSource("lyngbak").Schema(ctx, datasource.SchemaRequest{}, &resp)
	if diags := resp.Schema.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkDescriptions(t, "", resp.Schema.Attributes)
	rs := appSchema()
	for name := range resp.Schema.Attributes {
		_, ok := rs.Attributes[name]
		require(t, ok)
	}
	require(t, resp.Schema.Attributes["id"].IsOptional() && resp.Schema.Attributes["name"].IsOptional())
}
