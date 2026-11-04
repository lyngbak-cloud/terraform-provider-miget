package provider

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestSourceChanged(t *testing.T) {
	state := deploymentModel{
		Method:     types.StringValue("container_registry"),
		ImageURL:   types.StringValue("docker.io/library/nginx"),
		Tag:        types.StringValue("1.27-alpine"),
		RunCommand: types.StringValue("a"),
	}
	require(t, !sourceChanged(state, state))

	tag := state
	tag.Tag = types.StringValue("1.28-alpine")
	require(t, sourceChanged(tag, state))

	run := state
	run.RunCommand = types.StringValue("b")
	require(t, !sourceChanged(run, state))

	unknown := state
	unknown.Repository = types.StringUnknown()
	unknown.Tag = types.StringUnknown()
	require(t, !sourceChanged(unknown, state))
}

func appTFValue(t *testing.T, m appModel) tftypes.Value {
	t.Helper()
	ctx := context.Background()
	s := appSchema()
	m.Timeouts = timeouts.Value{Object: types.ObjectNull(map[string]attr.Type{
		"create": types.StringType, "update": types.StringType, "delete": types.StringType,
	})}
	if d := m.Deployment; d != nil {
		for _, l := range []*types.List{&d.Command, &d.Args, &d.SSHKeys} {
			if l.ElementType(ctx) == nil {
				*l = types.ListNull(types.StringType)
			}
		}
	}
	for _, v := range []*types.Map{&m.Env, &m.SecretFiles, &m.SecretFileNames, &m.PortIDs, &m.DomainIDs} {
		if v.ElementType(ctx) == nil {
			*v = types.MapNull(types.StringType)
		}
	}
	if m.Cronjobs.ElementType(ctx) == nil {
		m.Cronjobs = types.MapNull(types.ObjectType{AttrTypes: cronjobAttrTypes})
	}
	if m.CronjobIDs.ElementType(ctx) == nil {
		m.CronjobIDs = types.MapNull(types.StringType)
	}
	if m.Ports.ElementType(ctx) == nil {
		m.Ports = types.SetNull(types.ObjectType{AttrTypes: portAttrTypes})
	}
	if m.DomainDetails.ElementType(ctx) == nil {
		m.DomainDetails = types.MapNull(types.ObjectType{AttrTypes: domainDetailAttrTypes})
	}
	if m.Domains.ElementType(ctx) == nil {
		m.Domains = types.SetNull(types.StringType)
	}
	st := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	if diags := st.Set(ctx, &m); diags.HasError() {
		t.Fatal(diags)
	}
	return st.Raw
}

func modifyAppPlan(t *testing.T, config, plan, state appModel) appModel {
	t.Helper()
	ctx := context.Background()
	s := appSchema()
	req := resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: s, Raw: appTFValue(t, config)},
		Plan:   tfsdk.Plan{Schema: s, Raw: appTFValue(t, plan)},
		State:  tfsdk.State{Schema: s, Raw: appTFValue(t, state)},
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	(&appResource{}).ModifyPlan(ctx, req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var out appModel
	if diags := resp.Plan.Get(ctx, &out); diags.HasError() {
		t.Fatal(diags)
	}
	return out
}

func TestModifyPlan_periodDisabledClearsWindow(t *testing.T) {
	state := appModel{Scaling: &scalingModel{
		PeriodEnabled: types.BoolValue(true), ScalingStartTime: types.StringValue("08:00"), ScalingEndTime: types.StringValue("18:00"),
	}}
	config := appModel{Scaling: &scalingModel{PeriodEnabled: types.BoolValue(false)}}
	plan := appModel{Scaling: &scalingModel{
		PeriodEnabled: types.BoolValue(false), ScalingStartTime: types.StringValue("08:00"), ScalingEndTime: types.StringValue("18:00"),
	}}
	got := modifyAppPlan(t, config, plan, state)
	require(t, got.Scaling.ScalingStartTime.IsNull() && got.Scaling.ScalingEndTime.IsNull())

	config.Scaling.ScalingStartTime = types.StringValue("09:00")
	plan.Scaling.ScalingStartTime = types.StringValue("09:00")
	got = modifyAppPlan(t, config, plan, state)
	require(t, got.Scaling.ScalingStartTime.ValueString() == "09:00" && got.Scaling.ScalingEndTime.IsNull())
}

func TestModifyPlan_autoDeployDisabledClearsBranch(t *testing.T) {
	state := appModel{Deployment: &deploymentModel{
		Method: types.StringValue("github"), AutoDeployEnabled: types.BoolValue(true), AutoDeployBranch: types.StringValue("main"),
	}}
	config := appModel{Deployment: &deploymentModel{Method: types.StringValue("github"), AutoDeployEnabled: types.BoolValue(false)}}
	plan := appModel{Deployment: &deploymentModel{
		Method: types.StringValue("github"), AutoDeployEnabled: types.BoolValue(false), AutoDeployBranch: types.StringValue("main"),
	}}
	got := modifyAppPlan(t, config, plan, state)
	require(t, got.Deployment.AutoDeployBranch.IsNull())

	plan.Deployment.AutoDeployEnabled = types.BoolValue(true)
	config.Deployment.AutoDeployEnabled = types.BoolValue(true)
	got = modifyAppPlan(t, config, plan, state)
	require(t, got.Deployment.AutoDeployBranch.ValueString() == "main")
}

func validateAppConfig(t *testing.T, d deploymentModel) diag.Diagnostics {
	t.Helper()
	s := appSchema()
	req := resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: appTFValue(t, appModel{Deployment: &d})}}
	var resp resource.ValidateConfigResponse
	(&appResource{}).ValidateConfig(context.Background(), req, &resp)
	return resp.Diagnostics
}

func TestValidateConfig_deploymentMethodAttributes(t *testing.T) {
	ok := []deploymentModel{
		{Method: types.StringValue("container_registry"), ImageURL: types.StringValue("i"), Tag: types.StringValue("t"), Command: listFromStrings([]string{"x"})},
		{Method: types.StringValue("public_git"), RepositoryURL: types.StringValue("u"), RunCommand: types.StringValue("r"), UseDHI: types.BoolValue(true)},
		{Method: types.StringValue("github"), Repository: types.StringValue("o/r"), AutoDeployEnabled: types.BoolValue(true), AutoDeployBranch: types.StringValue("main")},
		{Method: types.StringValue("git_push"), DockerfilePath: types.StringValue("Dockerfile"), RunCommand: types.StringUnknown()},
	}
	for _, d := range ok {
		require(t, !validateAppConfig(t, d).HasError())
	}
	bad := []deploymentModel{
		{Method: types.StringValue("container_registry"), ImageURL: types.StringValue("i"), Branch: types.StringValue("main")},
		{Method: types.StringValue("public_git"), RepositoryURL: types.StringValue("u"), AutoDeployEnabled: types.BoolValue(true)},
		{Method: types.StringValue("git_push"), RunCommand: types.StringValue("r")},
		{Method: types.StringValue("kamal"), Command: listFromStrings([]string{"x"})},
		{Method: types.StringValue("github"), Repository: types.StringValue("o/r"), AutoDeployBranch: types.StringValue("main")},
		{Method: types.StringValue("github"), Repository: types.StringValue("o/r"), AutoDeployEnabled: types.BoolValue(false), AutoDeployBranch: types.StringValue("main")},
	}
	for _, d := range bad {
		require(t, validateAppConfig(t, d).HasError())
	}
}

func TestDeploymentFromAPI_gitPush(t *testing.T) {
	m := deploymentFromAPI(&lyngbak.AppDeploymentConfigState{Type: "git_push"}, "git_push")
	require(t, m.Method.ValueString() == "git_push")
	for _, v := range []types.String{
		m.ImageURL, m.Tag, m.Repository, m.RepositoryURL, m.Branch, m.CredentialID, m.DockerfilePath,
		m.BuildContext, m.ProjectPath, m.RunCommand, m.Language, m.BuildCommand, m.PreDeployCommand,
		m.PostDeployCommand, m.AutoDeployBranch, m.ParentAppID,
	} {
		require(t, v.IsNull())
	}
	require(t, m.UseDHI.IsNull() && m.AutoDeployEnabled.IsNull() && m.ParentImageAutoSync.IsNull())
	require(t, m.Command.IsNull() && m.Args.IsNull() && m.SSHKeys.IsNull())

	cr := deploymentFromAPI(&lyngbak.AppDeploymentConfigState{
		Type: "container_registry", ImageURL: lyngbak.Ptr("docker.io/library/nginx"), Tag: lyngbak.Ptr("1.27-alpine"),
		Command: []string{"nginx"},
	}, "container_registry")
	require(t, cr.ImageURL.ValueString() == "docker.io/library/nginx" && cr.Tag.ValueString() == "1.27-alpine")
	require(t, len(cr.Command.Elements()) == 1 && cr.Args.IsNull())
}

func TestHealthCheckRoundTrip(t *testing.T) {
	m := healthCheckModel{
		LivenessProbeEnabled:                     types.BoolValue(true),
		ReadinessProbeEnabled:                    types.BoolValue(false),
		StartupProbeEnabled:                      types.BoolValue(true),
		LivenessInAppFailureNotificationEnabled:  types.BoolValue(true),
		LivenessEmailFailureNotificationEnabled:  types.BoolValue(false),
		ReadinessInAppFailureNotificationEnabled: types.BoolValue(true),
		ReadinessEmailFailureNotificationEnabled: types.BoolValue(false),
		StartupInAppFailureNotificationEnabled:   types.BoolValue(true),
		StartupEmailFailureNotificationEnabled:   types.BoolValue(false),
		LivenessProbePath:                        types.StringValue("/"),
		ReadinessProbePath:                       types.StringValue("/ready"),
		StartupProbePath:                         types.StringNull(),
		LivenessProbeInitialDelaySeconds:         types.Int64Value(1),
		LivenessProbeTimeoutSeconds:              types.Int64Value(2),
		LivenessProbePeriodSeconds:               types.Int64Value(3),
		LivenessProbeFailureThreshold:            types.Int64Value(4),
		ReadinessProbeInitialDelaySeconds:        types.Int64Value(5),
		ReadinessProbeTimeoutSeconds:             types.Int64Value(6),
		ReadinessProbePeriodSeconds:              types.Int64Value(7),
		ReadinessProbeFailureThreshold:           types.Int64Value(8),
		StartupProbeInitialDelaySeconds:          types.Int64Value(9),
		StartupProbeTimeoutSeconds:               types.Int64Value(10),
		StartupProbePeriodSeconds:                types.Int64Value(11),
		StartupProbeFailureThreshold:             types.Int64Null(),
	}
	b, err := json.Marshal(healthCheckRequest(m))
	require(t, err == nil)
	var api lyngbak.AppHealthChecks
	require(t, json.Unmarshal(b, &api) == nil)
	require(t, healthCheckFromAPI(&api) == m)
}

func TestBlocksOmittedStayNull(t *testing.T) {
	ctx := context.Background()
	api := &lyngbak.App{
		State:            "started",
		DeploymentMethod: "git_push",
		DeploymentConfig: &lyngbak.AppDeploymentConfigState{Type: "git_push"},
		HealthChecks:     &lyngbak.AppHealthChecks{LivenessProbeEnabled: lyngbak.Ptr(true)},
		ScalingProfile:   &lyngbak.AppScalingProfile{Replicas: 1},
		BasicAuthEnabled: true, BasicAuthUsername: lyngbak.Ptr("u"),
	}
	var m appModel
	require(t, !appFromAPI(ctx, api, &m).HasError())
	require(t, m.Deployment == nil && m.HealthCheck == nil && m.Scaling == nil && m.BasicAuth == nil)
	require(t, m.DeployOnSourceChange.ValueBool())

	set := appModel{
		HealthCheck: &healthCheckModel{},
		Scaling:     &scalingModel{WithinResources: types.BoolValue(true), PeriodEnabled: types.BoolUnknown()},
		BasicAuth:   &basicAuthModel{Password: types.StringValue("p")},
	}
	require(t, !appFromAPI(ctx, api, &set).HasError())
	require(t, set.Deployment == nil)
	require(t, set.HealthCheck.LivenessProbeEnabled.ValueBool() && set.HealthCheck.LivenessProbePath.IsNull())
	require(t, set.Scaling.Replicas.ValueInt64() == 1 && set.Scaling.WithinResources.ValueBool() && set.Scaling.PeriodEnabled.IsNull())
	require(t, set.BasicAuth.Enabled.ValueBool() && set.BasicAuth.Username.ValueString() == "u" && set.BasicAuth.Password.ValueString() == "p")

	var defaults appModel
	seedImportedBlocks(&lyngbak.App{
		DeploymentMethod: "git_push",
		HealthChecks:     &lyngbak.AppHealthChecks{LivenessProbeEnabled: lyngbak.Ptr(false), ReadinessProbeEnabled: lyngbak.Ptr(false)},
		ScalingProfile:   &lyngbak.AppScalingProfile{Replicas: 1, CPUThreshold: lyngbak.Ptr(60), MemoryThreshold: lyngbak.Ptr(60), AutoMinReplicas: lyngbak.Ptr(0)},
	}, &defaults)
	require(t, defaults.Deployment == nil && defaults.HealthCheck == nil && defaults.Scaling == nil && defaults.BasicAuth == nil)

	var custom appModel
	seedImportedBlocks(&lyngbak.App{
		DeploymentMethod: "container_registry",
		HealthChecks:     &lyngbak.AppHealthChecks{LivenessProbeEnabled: lyngbak.Ptr(true)},
		ScalingProfile:   &lyngbak.AppScalingProfile{Replicas: 2},
		BasicAuthEnabled: true,
	}, &custom)
	require(t, custom.Deployment != nil && custom.HealthCheck != nil && custom.Scaling != nil && custom.BasicAuth != nil)

	for _, h := range []*lyngbak.AppHealthChecks{{LivenessProbePath: lyngbak.Ptr("/")}, {StartupProbeFailureThreshold: lyngbak.Ptr(3)}} {
		require(t, healthCheckCustomized(h))
	}
	for _, p := range []*lyngbak.AppScalingProfile{{Replicas: 1, AutoScalingEnabled: true}, {Replicas: 1, ScalingStartTime: lyngbak.Ptr("08:00")}} {
		require(t, scalingCustomized(p))
	}
}
