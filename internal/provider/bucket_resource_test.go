package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestBucketPolicyNormalized(t *testing.T) {
	ctx := context.Background()
	a := jsontypes.NewNormalizedValue(`{"a":1}`)
	b := jsontypes.NewNormalizedValue(`{ "a" : 1 }`)
	eq, diags := a.StringSemanticEquals(ctx, b)
	if diags.HasError() {
		t.Fatal(diags)
	}
	require(t, eq)
	c := jsontypes.NewNormalizedValue(`{"a":2}`)
	eq, diags = a.StringSemanticEquals(ctx, c)
	if diags.HasError() {
		t.Fatal(diags)
	}
	require(t, !eq)
}

func TestBucketSchema(t *testing.T) {
	ctx := context.Background()
	s := bucketSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	for _, name := range []string{"s3_access_key", "s3_secret_key"} {
		a, ok := s.Attributes[name].(schema.StringAttribute)
		require(t, ok)
		require(t, a.Sensitive && a.Computed)
	}
	rid, ok := s.Attributes["resource_id"].(schema.StringAttribute)
	require(t, ok)
	require(t, rid.Required)
	require(t, len(rid.PlanModifiers) == 1)
	policy, ok := s.Attributes["policy"].(schema.StringAttribute)
	require(t, ok)
	_, isJSON := policy.CustomType.(jsontypes.NormalizedType)
	require(t, isJSON)
	require(t, policy.Optional && !policy.Computed)
}

func TestDiskSizeFromQuota(t *testing.T) {
	cases := []struct {
		name  string
		prior types.Float64
		quota int64
		want  float64
	}{
		{"prior 0.1", types.Float64Value(0.1), 107374182, 0.1},
		{"prior 0.3", types.Float64Value(0.3), 322122547, 0.3},
		{"prior 1.5", types.Float64Value(1.5), 1610612736, 1.5},
		{"null prior", types.Float64Null(), 107374182, 0.1},
		{"unknown prior", types.Float64Unknown(), 322122547, 0.3},
		{"drifted prior", types.Float64Value(0.1), 214748364, 0.2},
		{"import 1.5", types.Float64Null(), 1610612736, 1.5},
	}
	for _, c := range cases {
		got := diskSizeFromQuota(c.prior, c.quota)
		if got.IsNull() || got.IsUnknown() || got.ValueFloat64() != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestBucketModifyPlanProjectID(t *testing.T) {
	ctx := context.Background()
	s := bucketSchema()
	build := func(project types.String) bucketModel {
		return bucketModel{
			ID: types.StringValue("b"), Label: types.StringValue("l"), ResourceID: types.StringValue("r"),
			ProjectID: project, Visibility: types.StringValue("private_access"), DiskSize: types.Float64Value(0.1),
			Policy: jsontypes.NewNormalizedNull(), ACL: types.StringNull(), Name: types.StringValue("n"),
			State: types.StringValue("active"), S3Endpoint: types.StringValue("e"), PublicEndpoint: types.StringNull(),
			RegionCode: types.StringValue("eu"), S3AccessKey: types.StringValue("a"), S3SecretKey: types.StringValue("s"),
			Timeouts: timeouts.Value{Object: types.ObjectNull(map[string]attr.Type{
				"create": types.StringType, "update": types.StringType, "delete": types.StringType,
			})},
		}
	}
	run := func(state *bucketModel, config, plan bucketModel) (bucketModel, bool) {
		req := resource.ModifyPlanRequest{Config: tfsdk.Config{Schema: s}, Plan: tfsdk.Plan{Schema: s}, State: tfsdk.State{Schema: s}}
		cfg := tfsdk.State{Schema: s}
		if d := cfg.Set(ctx, &config); d.HasError() {
			t.Fatal(d)
		}
		req.Config.Raw = cfg.Raw
		if state != nil {
			if d := req.State.Set(ctx, state); d.HasError() {
				t.Fatal(d)
			}
		} else {
			req.State.Raw = tftypes.NewValue(s.Type().TerraformType(ctx), nil)
		}
		if d := req.Plan.Set(ctx, &plan); d.HasError() {
			t.Fatal(d)
		}
		resp := resource.ModifyPlanResponse{Plan: req.Plan}
		(&bucketResource{}).ModifyPlan(ctx, req, &resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		var out bucketModel
		resp.Plan.Get(ctx, &out)
		return out, true
	}
	prior := build(types.StringValue("p1"))
	got, _ := run(&prior, build(types.StringNull()), build(types.StringUnknown()))
	if got.ProjectID.ValueString() != "p1" {
		t.Errorf("unknown project not restored: %v", got.ProjectID)
	}
	prior = build(types.StringNull())
	got, _ = run(&prior, build(types.StringNull()), build(types.StringUnknown()))
	if !got.ProjectID.IsNull() {
		t.Errorf("null project not restored: %v", got.ProjectID)
	}
	prior = build(types.StringValue("p1"))
	got, _ = run(&prior, build(types.StringValue("p2")), build(types.StringValue("p2")))
	if got.ProjectID.ValueString() != "p2" {
		t.Errorf("configured project overwritten: %v", got.ProjectID)
	}
	got, _ = run(nil, build(types.StringNull()), build(types.StringUnknown()))
	if !got.ProjectID.IsUnknown() {
		t.Errorf("create plan changed: %v", got.ProjectID)
	}
	for _, from := range []types.String{types.StringValue("p1"), types.StringNull()} {
		prior = build(from)
		got, _ = run(&prior, build(types.StringUnknown()), build(types.StringUnknown()))
		if !got.ProjectID.IsUnknown() {
			t.Errorf("unknown configured project from %v replaced: %v", from, got.ProjectID)
		}
	}
}
