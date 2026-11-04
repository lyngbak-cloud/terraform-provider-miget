package provider

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

type deploymentModel struct {
	Method              types.String `tfsdk:"method"`
	ImageURL            types.String `tfsdk:"image_url"`
	Tag                 types.String `tfsdk:"tag"`
	Repository          types.String `tfsdk:"repository"`
	RepositoryURL       types.String `tfsdk:"repository_url"`
	Branch              types.String `tfsdk:"branch"`
	CredentialID        types.String `tfsdk:"credential_id"`
	DockerfilePath      types.String `tfsdk:"dockerfile_path"`
	BuildContext        types.String `tfsdk:"build_context"`
	ProjectPath         types.String `tfsdk:"project_path"`
	RunCommand          types.String `tfsdk:"run_command"`
	Language            types.String `tfsdk:"language"`
	BuildCommand        types.String `tfsdk:"build_command"`
	PreDeployCommand    types.String `tfsdk:"pre_deploy_command"`
	PostDeployCommand   types.String `tfsdk:"post_deploy_command"`
	AutoDeployBranch    types.String `tfsdk:"auto_deploy_branch"`
	ParentAppID         types.String `tfsdk:"parent_app_id"`
	UseDHI              types.Bool   `tfsdk:"use_dhi"`
	AutoDeployEnabled   types.Bool   `tfsdk:"auto_deploy_enabled"`
	ParentImageAutoSync types.Bool   `tfsdk:"parent_image_auto_sync"`
	Command             types.List   `tfsdk:"command"`
	Args                types.List   `tfsdk:"args"`
	SSHKeys             types.List   `tfsdk:"ssh_keys"`
}

type healthCheckModel struct {
	LivenessProbeEnabled                     types.Bool   `tfsdk:"liveness_probe_enabled"`
	ReadinessProbeEnabled                    types.Bool   `tfsdk:"readiness_probe_enabled"`
	StartupProbeEnabled                      types.Bool   `tfsdk:"startup_probe_enabled"`
	LivenessInAppFailureNotificationEnabled  types.Bool   `tfsdk:"liveness_in_app_failure_notification_enabled"`
	LivenessEmailFailureNotificationEnabled  types.Bool   `tfsdk:"liveness_email_failure_notification_enabled"`
	ReadinessInAppFailureNotificationEnabled types.Bool   `tfsdk:"readiness_in_app_failure_notification_enabled"`
	ReadinessEmailFailureNotificationEnabled types.Bool   `tfsdk:"readiness_email_failure_notification_enabled"`
	StartupInAppFailureNotificationEnabled   types.Bool   `tfsdk:"startup_in_app_failure_notification_enabled"`
	StartupEmailFailureNotificationEnabled   types.Bool   `tfsdk:"startup_email_failure_notification_enabled"`
	LivenessProbePath                        types.String `tfsdk:"liveness_probe_path"`
	ReadinessProbePath                       types.String `tfsdk:"readiness_probe_path"`
	StartupProbePath                         types.String `tfsdk:"startup_probe_path"`
	LivenessProbeInitialDelaySeconds         types.Int64  `tfsdk:"liveness_probe_initial_delay_seconds"`
	LivenessProbeTimeoutSeconds              types.Int64  `tfsdk:"liveness_probe_timeout_seconds"`
	LivenessProbePeriodSeconds               types.Int64  `tfsdk:"liveness_probe_period_seconds"`
	LivenessProbeFailureThreshold            types.Int64  `tfsdk:"liveness_probe_failure_threshold"`
	ReadinessProbeInitialDelaySeconds        types.Int64  `tfsdk:"readiness_probe_initial_delay_seconds"`
	ReadinessProbeTimeoutSeconds             types.Int64  `tfsdk:"readiness_probe_timeout_seconds"`
	ReadinessProbePeriodSeconds              types.Int64  `tfsdk:"readiness_probe_period_seconds"`
	ReadinessProbeFailureThreshold           types.Int64  `tfsdk:"readiness_probe_failure_threshold"`
	StartupProbeInitialDelaySeconds          types.Int64  `tfsdk:"startup_probe_initial_delay_seconds"`
	StartupProbeTimeoutSeconds               types.Int64  `tfsdk:"startup_probe_timeout_seconds"`
	StartupProbePeriodSeconds                types.Int64  `tfsdk:"startup_probe_period_seconds"`
	StartupProbeFailureThreshold             types.Int64  `tfsdk:"startup_probe_failure_threshold"`
}

type scalingModel struct {
	Replicas           types.Int64  `tfsdk:"replicas"`
	AutoScalingEnabled types.Bool   `tfsdk:"auto_scaling_enabled"`
	AutoMinReplicas    types.Int64  `tfsdk:"auto_min_replicas"`
	AutoMaxReplicas    types.Int64  `tfsdk:"auto_max_replicas"`
	ScalingStartTime   types.String `tfsdk:"scaling_start_time"`
	ScalingEndTime     types.String `tfsdk:"scaling_end_time"`
	WithinResources    types.Bool   `tfsdk:"within_resources"`
	CPUThreshold       types.Int64  `tfsdk:"cpu_threshold"`
	MemoryThreshold    types.Int64  `tfsdk:"memory_threshold"`
	PeriodEnabled      types.Bool   `tfsdk:"period_enabled"`
}

type basicAuthModel struct {
	Enabled  types.Bool   `tfsdk:"enabled"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
}

var deploymentMethods = []string{"git_push", "parent_image", "container_registry", "github", "public_git", "kamal"}

func optString(desc string, v ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true, MarkdownDescription: desc, Validators: v,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseNonNullStateForUnknown()},
	}
}

func optBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
	}
}

func optInt64(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{
		Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseNonNullStateForUnknown()},
	}
}

func optStringList(desc string) schema.ListAttribute {
	return schema.ListAttribute{
		Optional: true, Computed: true, ElementType: types.StringType, MarkdownDescription: desc,
		Validators:    []validator.List{listvalidator.SizeAtLeast(1)},
		PlanModifiers: []planmodifier.List{listplanmodifier.UseNonNullStateForUnknown()},
	}
}

func deploymentAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"method": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "Deployment method: `git_push`, `parent_image`, `container_registry`, `github`, `public_git` or `kamal`. Changing it rebuilds the deployment configuration from the attributes set here.",
			Validators:          []validator.String{stringvalidator.OneOf(deploymentMethods...)},
		},
		"image_url":              optString("Container image reference without scheme or tag, for example `docker.io/library/nginx` (`container_registry`)."),
		"tag":                    optString("Container image tag (`container_registry`). The API defaults it to `latest`.", stringvalidator.LengthAtLeast(1)),
		"repository":             optString("GitHub repository in `owner/repo` form (`github`)."),
		"repository_url":         optString("Full HTTPS Git repository URL (`public_git`)."),
		"branch":                 optString("Branch to deploy (`github`, `public_git`). The API defaults it to `main`."),
		"credential_id":          optString("UUID of a stored registry or Git credential (`container_registry`, `github`, `public_git`)."),
		"dockerfile_path":        optString("Path to the Dockerfile (`github`, `public_git`, `git_push`).", stringvalidator.LengthAtLeast(1)),
		"build_context":          optString("Docker build context path (`github`, `public_git`, `git_push`).", stringvalidator.LengthAtLeast(1)),
		"project_path":           optString("Subdirectory to build from, for monorepos (`github`, `public_git`)."),
		"run_command":            optString("Start command override (`github`, `public_git`)."),
		"language":               optString("Language to build with; required by builder `custom` (`github`, `public_git`)."),
		"build_command":          optString("Build command; required by builder `custom` (`github`, `public_git`)."),
		"pre_deploy_command":     optString("Command run once before the new release starts (`github`, `public_git`)."),
		"post_deploy_command":    optString("Command run once after a successful deploy (`github`, `public_git`)."),
		"auto_deploy_branch":     optString("Branch that triggers auto-deploy (`github`); requires `auto_deploy_enabled = true`."),
		"parent_app_id":          optString("UUID of the parent app whose image is used (`parent_image`)."),
		"use_dhi":                optBool("Build on Docker Hardened Images (`github`, `public_git`, `git_push`)."),
		"auto_deploy_enabled":    optBool("Deploy automatically on push (`github`)."),
		"parent_image_auto_sync": optBool("Deploy automatically when the parent image changes (`parent_image`)."),
		"command":                optStringList("Container ENTRYPOINT override (`container_registry`)."),
		"args":                   optStringList("Container CMD override (`container_registry`)."),
		"ssh_keys":               optStringList("SSH public keys for deployment access (`kamal`)."),
	}
}

func healthCheckAttributes() map[string]schema.Attribute {
	out := map[string]schema.Attribute{}
	for _, p := range []string{"liveness", "readiness", "startup"} {
		out[p+"_probe_enabled"] = optBool(fmt.Sprintf("Enable the %s probe.", p))
		out[p+"_probe_path"] = optString(fmt.Sprintf("HTTP path the %s probe requests.", p))
		out[p+"_probe_initial_delay_seconds"] = optInt64(fmt.Sprintf("Seconds to wait before the first %s probe.", p))
		out[p+"_probe_timeout_seconds"] = optInt64(fmt.Sprintf("Seconds before a %s probe times out.", p))
		out[p+"_probe_period_seconds"] = optInt64(fmt.Sprintf("Seconds between %s probes.", p))
		out[p+"_probe_failure_threshold"] = optInt64(fmt.Sprintf("Consecutive %s probe failures before the probe fails.", p))
		out[p+"_in_app_failure_notification_enabled"] = optBool(fmt.Sprintf("Send an in-app notification when the %s probe fails.", p))
		out[p+"_email_failure_notification_enabled"] = optBool(fmt.Sprintf("Send an email when the %s probe fails.", p))
	}
	return out
}

func scalingAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"replicas":             optInt64("Fixed number of instances, used when auto-scaling is disabled."),
		"auto_scaling_enabled": optBool("Scale horizontally on CPU and memory usage."),
		"auto_min_replicas":    optInt64("Minimum number of instances when auto-scaling."),
		"auto_max_replicas":    optInt64("Maximum number of instances when auto-scaling."),
		"scaling_start_time":   optString("Start of the scheduled scaling window, `HH:MM` (24-hour)."),
		"scaling_end_time":     optString("End of the scheduled scaling window, `HH:MM` (24-hour)."),
		"within_resources":     optBool("Accepted by the API but currently ignored by it. It is not returned, so it is not imported and drift is not detected."),
		"cpu_threshold":        optInt64("CPU usage percentage that triggers a scale-up (1-100)."),
		"memory_threshold":     optInt64("Memory usage percentage that triggers a scale-up (1-100)."),
		"period_enabled":       optBool("Enable the scheduled scaling window; `false` clears the window times. The API does not return it, so it is not imported and drift is not detected."),
	}
}

func basicAuthAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"enabled": schema.BoolAttribute{
			Optional: true, Computed: true, Default: booldefault.StaticBool(true),
			MarkdownDescription: "Enforce HTTP Basic Auth on the app's ingress. Defaults to `true`.",
		},
		"username": optString("Basic Auth username; required when `enabled` is `true`."),
		"password": schema.StringAttribute{
			Optional: true, Sensitive: true,
			MarkdownDescription: "Basic Auth password; required when first enabling Basic Auth. Write-only: the API never returns it, so it is not imported and drift is not detected.",
		},
	}
}

func appBlockAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"deployment": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Deployment source. Authoritative when set; removing an attribute from the block keeps its current value. When omitted the app is created with `git_push` and the deployment is not managed.",
			Attributes:          deploymentAttributes(),
		},
		"health_check": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Liveness, readiness and startup probes. Authoritative when set; removing an attribute from the block keeps its current value, and removing the block leaves the settings on the app unchanged.",
			Attributes:          healthCheckAttributes(),
		},
		"scaling": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Replica count and auto-scaling. Not available on free plans. Authoritative when set; removing an attribute from the block keeps its current value, and removing the block leaves the settings on the app unchanged.",
			Attributes:          scalingAttributes(),
		},
		"basic_auth": schema.SingleNestedAttribute{
			Optional:            true,
			MarkdownDescription: "HTTP Basic Auth on the app's ingress. Authoritative when set; removing the block leaves the settings on the app unchanged.",
			Attributes:          basicAuthAttributes(),
		},
		"project_variables_enabled":    optBool("Whether the app also receives its project's environment variables."),
		"project_secret_files_enabled": optBool("Whether the app also mounts its project's secret files."),
		"deploy_on_source_change": schema.BoolAttribute{
			Optional: true, Computed: true, Default: booldefault.StaticBool(true),
			MarkdownDescription: "Trigger a deployment when `deployment` changes its image, tag, repository, branch, Dockerfile path or build context. On create, the API deploys `container_registry`, `github` and `public_git` apps itself, and the provider deploys a `parent_image` app when this is `true`. Has no effect for `git_push` and `kamal`. Defaults to `true`.",
		},
	}
}

func stringPtr(v types.String) *string {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return lyngbak.Ptr(v.ValueString())
}

func int64Ptr(v types.Int64) *int64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return lyngbak.Ptr(v.ValueInt64())
}

func int64FromAPI(v *int) types.Int64 {
	if v == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*v))
}

func stringList(l types.List) []string {
	if l.IsNull() || l.IsUnknown() {
		return nil
	}
	var out []string
	for _, e := range l.Elements() {
		if s, ok := e.(types.String); ok {
			out = append(out, s.ValueString())
		}
	}
	return out
}

func listFromStrings(in []string) types.List {
	if in == nil {
		return types.ListNull(types.StringType)
	}
	elems := make([]attr.Value, len(in))
	for i, s := range in {
		elems[i] = types.StringValue(s)
	}
	return types.ListValueMust(types.StringType, elems)
}

func knownOrNull[T interface{ IsUnknown() bool }](v, null T) T {
	if v.IsUnknown() {
		return null
	}
	return v
}

func deploymentFromAPI(c *lyngbak.AppDeploymentConfigState, method string) deploymentModel {
	if c == nil {
		c = &lyngbak.AppDeploymentConfigState{}
	}
	return deploymentModel{
		Method:              types.StringValue(method),
		ImageURL:            types.StringPointerValue(c.ImageURL),
		Tag:                 types.StringPointerValue(c.Tag),
		Repository:          types.StringPointerValue(c.Repository),
		RepositoryURL:       types.StringPointerValue(c.RepositoryURL),
		Branch:              types.StringPointerValue(c.Branch),
		CredentialID:        types.StringPointerValue(c.CredentialID),
		DockerfilePath:      types.StringPointerValue(c.DockerfilePath),
		BuildContext:        types.StringPointerValue(c.BuildContext),
		ProjectPath:         types.StringPointerValue(c.ProjectPath),
		RunCommand:          types.StringPointerValue(c.RunCommand),
		Language:            types.StringPointerValue(c.Language),
		BuildCommand:        types.StringPointerValue(c.BuildCommand),
		PreDeployCommand:    types.StringPointerValue(c.PreDeployCommand),
		PostDeployCommand:   types.StringPointerValue(c.PostDeployCommand),
		AutoDeployBranch:    types.StringPointerValue(c.AutoDeployBranch),
		ParentAppID:         types.StringPointerValue(c.ParentAppID),
		UseDHI:              types.BoolPointerValue(c.UseDHI),
		AutoDeployEnabled:   types.BoolPointerValue(c.AutoDeployEnabled),
		ParentImageAutoSync: types.BoolPointerValue(c.ParentImageAutoSync),
		Command:             listFromStrings(c.Command),
		Args:                listFromStrings(c.Args),
		SSHKeys:             listFromStrings(c.SSHKeys),
	}
}

func deploymentCreateConfig(m deploymentModel) *lyngbak.AppDeploymentConfig {
	return &lyngbak.AppDeploymentConfig{
		CredentialID:        m.CredentialID.ValueString(),
		ImageURL:            m.ImageURL.ValueString(),
		Tag:                 m.Tag.ValueString(),
		Repository:          m.Repository.ValueString(),
		Branch:              m.Branch.ValueString(),
		DockerfilePath:      m.DockerfilePath.ValueString(),
		BuildContext:        m.BuildContext.ValueString(),
		AutoDeployEnabled:   boolPtr(m.AutoDeployEnabled),
		AutoDeployBranch:    m.AutoDeployBranch.ValueString(),
		ParentAppID:         m.ParentAppID.ValueString(),
		ParentImageAutoSync: boolPtr(m.ParentImageAutoSync),
		SSHKeys:             stringList(m.SSHKeys),
		Command:             stringList(m.Command),
		Args:                stringList(m.Args),
		RepositoryURL:       m.RepositoryURL.ValueString(),
		ProjectPath:         m.ProjectPath.ValueString(),
		RunCommand:          m.RunCommand.ValueString(),
		Language:            m.Language.ValueString(),
		BuildCommand:        m.BuildCommand.ValueString(),
		PreDeployCommand:    m.PreDeployCommand.ValueString(),
		PostDeployCommand:   m.PostDeployCommand.ValueString(),
		UseDHI:              boolPtr(m.UseDHI),
	}
}

func deploymentUpdateRequest(plan deploymentModel) *lyngbak.UpdateAppDeploymentRequest {
	return &lyngbak.UpdateAppDeploymentRequest{
		DeploymentMethod: plan.Method.ValueString(),
		DeploymentConfig: &lyngbak.UpdateAppDeploymentConfig{
			CredentialID:        plan.CredentialID.ValueString(),
			ImageURL:            plan.ImageURL.ValueString(),
			Tag:                 plan.Tag.ValueString(),
			Command:             stringList(plan.Command),
			Args:                stringList(plan.Args),
			ParentAppID:         plan.ParentAppID.ValueString(),
			ParentImageAutoSync: boolPtr(plan.ParentImageAutoSync),
			SSHKeys:             stringList(plan.SSHKeys),
			RepositoryURL:       plan.RepositoryURL.ValueString(),
			Repository:          plan.Repository.ValueString(),
			Branch:              stringPtr(plan.Branch),
			AutoDeployBranch:    stringPtr(plan.AutoDeployBranch),
			DockerfilePath:      stringPtr(plan.DockerfilePath),
			BuildContext:        stringPtr(plan.BuildContext),
			ProjectPath:         stringPtr(plan.ProjectPath),
			RunCommand:          stringPtr(plan.RunCommand),
			Language:            stringPtr(plan.Language),
			BuildCommand:        stringPtr(plan.BuildCommand),
			PreDeployCommand:    stringPtr(plan.PreDeployCommand),
			PostDeployCommand:   stringPtr(plan.PostDeployCommand),
			AutoDeployEnabled:   boolPtr(plan.AutoDeployEnabled),
			UseDHI:              boolPtr(plan.UseDHI),
		},
	}
}

func sourceChanged(plan, state deploymentModel) bool {
	for _, p := range [][2]types.String{
		{plan.ImageURL, state.ImageURL},
		{plan.Tag, state.Tag},
		{plan.Repository, state.Repository},
		{plan.RepositoryURL, state.RepositoryURL},
		{plan.Branch, state.Branch},
		{plan.DockerfilePath, state.DockerfilePath},
		{plan.BuildContext, state.BuildContext},
	} {
		if !p[0].IsUnknown() && !p[0].Equal(p[1]) {
			return true
		}
	}
	return false
}

func healthCheckFromAPI(h *lyngbak.AppHealthChecks) healthCheckModel {
	return healthCheckModel{
		LivenessProbeEnabled:                     types.BoolPointerValue(h.LivenessProbeEnabled),
		ReadinessProbeEnabled:                    types.BoolPointerValue(h.ReadinessProbeEnabled),
		StartupProbeEnabled:                      types.BoolPointerValue(h.StartupProbeEnabled),
		LivenessInAppFailureNotificationEnabled:  types.BoolPointerValue(h.LivenessInAppFailureNotificationEnabled),
		LivenessEmailFailureNotificationEnabled:  types.BoolPointerValue(h.LivenessEmailFailureNotificationEnabled),
		ReadinessInAppFailureNotificationEnabled: types.BoolPointerValue(h.ReadinessInAppFailureNotificationEnabled),
		ReadinessEmailFailureNotificationEnabled: types.BoolPointerValue(h.ReadinessEmailFailureNotificationEnabled),
		StartupInAppFailureNotificationEnabled:   types.BoolPointerValue(h.StartupInAppFailureNotificationEnabled),
		StartupEmailFailureNotificationEnabled:   types.BoolPointerValue(h.StartupEmailFailureNotificationEnabled),
		LivenessProbePath:                        types.StringPointerValue(h.LivenessProbePath),
		ReadinessProbePath:                       types.StringPointerValue(h.ReadinessProbePath),
		StartupProbePath:                         types.StringPointerValue(h.StartupProbePath),
		LivenessProbeInitialDelaySeconds:         int64FromAPI(h.LivenessProbeInitialDelaySeconds),
		LivenessProbeTimeoutSeconds:              int64FromAPI(h.LivenessProbeTimeoutSeconds),
		LivenessProbePeriodSeconds:               int64FromAPI(h.LivenessProbePeriodSeconds),
		LivenessProbeFailureThreshold:            int64FromAPI(h.LivenessProbeFailureThreshold),
		ReadinessProbeInitialDelaySeconds:        int64FromAPI(h.ReadinessProbeInitialDelaySeconds),
		ReadinessProbeTimeoutSeconds:             int64FromAPI(h.ReadinessProbeTimeoutSeconds),
		ReadinessProbePeriodSeconds:              int64FromAPI(h.ReadinessProbePeriodSeconds),
		ReadinessProbeFailureThreshold:           int64FromAPI(h.ReadinessProbeFailureThreshold),
		StartupProbeInitialDelaySeconds:          int64FromAPI(h.StartupProbeInitialDelaySeconds),
		StartupProbeTimeoutSeconds:               int64FromAPI(h.StartupProbeTimeoutSeconds),
		StartupProbePeriodSeconds:                int64FromAPI(h.StartupProbePeriodSeconds),
		StartupProbeFailureThreshold:             int64FromAPI(h.StartupProbeFailureThreshold),
	}
}

func healthCheckRequest(m healthCheckModel) *lyngbak.UpdateAppHealthChecksRequest {
	return &lyngbak.UpdateAppHealthChecksRequest{
		LivenessProbeEnabled:                     boolPtr(m.LivenessProbeEnabled),
		ReadinessProbeEnabled:                    boolPtr(m.ReadinessProbeEnabled),
		StartupProbeEnabled:                      boolPtr(m.StartupProbeEnabled),
		LivenessInAppFailureNotificationEnabled:  boolPtr(m.LivenessInAppFailureNotificationEnabled),
		LivenessEmailFailureNotificationEnabled:  boolPtr(m.LivenessEmailFailureNotificationEnabled),
		ReadinessInAppFailureNotificationEnabled: boolPtr(m.ReadinessInAppFailureNotificationEnabled),
		ReadinessEmailFailureNotificationEnabled: boolPtr(m.ReadinessEmailFailureNotificationEnabled),
		StartupInAppFailureNotificationEnabled:   boolPtr(m.StartupInAppFailureNotificationEnabled),
		StartupEmailFailureNotificationEnabled:   boolPtr(m.StartupEmailFailureNotificationEnabled),
		LivenessProbePath:                        stringPtr(m.LivenessProbePath),
		ReadinessProbePath:                       stringPtr(m.ReadinessProbePath),
		StartupProbePath:                         stringPtr(m.StartupProbePath),
		LivenessProbeInitialDelaySeconds:         int64Ptr(m.LivenessProbeInitialDelaySeconds),
		LivenessProbeTimeoutSeconds:              int64Ptr(m.LivenessProbeTimeoutSeconds),
		LivenessProbePeriodSeconds:               int64Ptr(m.LivenessProbePeriodSeconds),
		LivenessProbeFailureThreshold:            int64Ptr(m.LivenessProbeFailureThreshold),
		ReadinessProbeInitialDelaySeconds:        int64Ptr(m.ReadinessProbeInitialDelaySeconds),
		ReadinessProbeTimeoutSeconds:             int64Ptr(m.ReadinessProbeTimeoutSeconds),
		ReadinessProbePeriodSeconds:              int64Ptr(m.ReadinessProbePeriodSeconds),
		ReadinessProbeFailureThreshold:           int64Ptr(m.ReadinessProbeFailureThreshold),
		StartupProbeInitialDelaySeconds:          int64Ptr(m.StartupProbeInitialDelaySeconds),
		StartupProbeTimeoutSeconds:               int64Ptr(m.StartupProbeTimeoutSeconds),
		StartupProbePeriodSeconds:                int64Ptr(m.StartupProbePeriodSeconds),
		StartupProbeFailureThreshold:             int64Ptr(m.StartupProbeFailureThreshold),
	}
}

func scalingFromAPI(p *lyngbak.AppScalingProfile, prior scalingModel) scalingModel {
	return scalingModel{
		Replicas:           types.Int64Value(int64(p.Replicas)),
		AutoScalingEnabled: types.BoolValue(p.AutoScalingEnabled),
		AutoMinReplicas:    int64FromAPI(p.AutoMinReplicas),
		AutoMaxReplicas:    int64FromAPI(p.AutoMaxReplicas),
		ScalingStartTime:   types.StringPointerValue(p.ScalingStartTime),
		ScalingEndTime:     types.StringPointerValue(p.ScalingEndTime),
		WithinResources:    knownOrNull(prior.WithinResources, types.BoolNull()),
		CPUThreshold:       int64FromAPI(p.CPUThreshold),
		MemoryThreshold:    int64FromAPI(p.MemoryThreshold),
		PeriodEnabled:      knownOrNull(prior.PeriodEnabled, types.BoolNull()),
	}
}

func scalingRequest(m scalingModel) *lyngbak.UpdateAppScalingProfileRequest {
	return &lyngbak.UpdateAppScalingProfileRequest{
		Replicas:           int64Ptr(m.Replicas),
		AutoScalingEnabled: boolPtr(m.AutoScalingEnabled),
		AutoMinReplicas:    int64Ptr(m.AutoMinReplicas),
		AutoMaxReplicas:    int64Ptr(m.AutoMaxReplicas),
		ScalingStartTime:   stringPtr(m.ScalingStartTime),
		ScalingEndTime:     stringPtr(m.ScalingEndTime),
		WithinResources:    boolPtr(m.WithinResources),
		CPUThreshold:       int64Ptr(m.CPUThreshold),
		MemoryThreshold:    int64Ptr(m.MemoryThreshold),
		PeriodEnabled:      boolPtr(m.PeriodEnabled),
	}
}

func basicAuthRequest(m basicAuthModel) *lyngbak.UpdateAppSecurityRequest {
	return &lyngbak.UpdateAppSecurityRequest{
		BasicAuthEnabled:  boolPtr(m.Enabled),
		BasicAuthUsername: m.Username.ValueString(),
		BasicAuthPassword: m.Password.ValueString(),
	}
}

func healthCheckCustomized(h *lyngbak.AppHealthChecks) bool {
	if h == nil {
		return false
	}
	v := reflect.ValueOf(*h)
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.IsNil() {
			continue
		}
		if b, ok := f.Interface().(*bool); ok && !*b {
			continue
		}
		return true
	}
	return false
}

func scalingCustomized(p *lyngbak.AppScalingProfile) bool {
	return p != nil && (p.Replicas != 1 || p.AutoScalingEnabled || p.ScalingStartTime != nil || p.ScalingEndTime != nil)
}

func seedImportedBlocks(a *lyngbak.App, m *appModel) {
	if a.DeploymentMethod != "" && a.DeploymentMethod != "git_push" {
		m.Deployment = &deploymentModel{}
	}
	if healthCheckCustomized(a.HealthChecks) {
		m.HealthCheck = &healthCheckModel{}
	}
	if scalingCustomized(a.ScalingProfile) {
		m.Scaling = &scalingModel{}
	}
	if a.BasicAuthEnabled {
		m.BasicAuth = &basicAuthModel{}
	}
}

func appBlocksFromAPI(a *lyngbak.App, m *appModel) {
	if m.Deployment != nil {
		d := deploymentFromAPI(a.DeploymentConfig, a.DeploymentMethod)
		m.Deployment = &d
	}
	if m.HealthCheck != nil {
		hc := a.HealthChecks
		if hc == nil {
			hc = &lyngbak.AppHealthChecks{}
		}
		h := healthCheckFromAPI(hc)
		m.HealthCheck = &h
	}
	if m.Scaling != nil {
		p := a.ScalingProfile
		if p == nil {
			p = &lyngbak.AppScalingProfile{Replicas: 1}
		}
		s := scalingFromAPI(p, *m.Scaling)
		m.Scaling = &s
	}
	if m.BasicAuth != nil {
		m.BasicAuth = &basicAuthModel{
			Enabled:  types.BoolValue(a.BasicAuthEnabled),
			Username: types.StringPointerValue(a.BasicAuthUsername),
			Password: knownOrNull(m.BasicAuth.Password, types.StringNull()),
		}
	}
	m.ProjectVariablesEnabled = types.BoolValue(a.ProjectVariablesEnabled)
	m.ProjectSecretFilesEnabled = types.BoolValue(a.ProjectSecretFilesEnabled)
	if m.DeployOnSourceChange.IsNull() {
		m.DeployOnSourceChange = types.BoolValue(true)
	}
}

func appBasicAuthStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	if plan.BasicAuth == nil {
		return nil
	}
	want := basicAuthRequest(*plan.BasicAuth)
	if state.BasicAuth != nil && reflect.DeepEqual(want, basicAuthRequest(*state.BasicAuth)) {
		return nil
	}
	if _, err := c.Apps.UpdateSecurity(ctx, uuid, want); err != nil {
		return diagFromError("Unable to update app basic auth", err)
	}
	return nil
}

func appHealthCheckStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	if plan.HealthCheck == nil {
		return nil
	}
	want := healthCheckRequest(*plan.HealthCheck)
	if reflect.DeepEqual(want, &lyngbak.UpdateAppHealthChecksRequest{}) {
		return nil
	}
	if state.HealthCheck != nil && reflect.DeepEqual(want, healthCheckRequest(*state.HealthCheck)) {
		return nil
	}
	if _, err := c.Apps.UpdateHealthChecks(ctx, uuid, want); err != nil {
		return diagFromError("Unable to update app health checks", err)
	}
	return nil
}

func appScalingStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	if plan.Scaling == nil {
		return nil
	}
	want := scalingRequest(*plan.Scaling)
	if reflect.DeepEqual(want, &lyngbak.UpdateAppScalingProfileRequest{}) {
		return nil
	}
	if state.Scaling != nil && reflect.DeepEqual(want, scalingRequest(*state.Scaling)) {
		return nil
	}
	if _, err := c.Apps.UpdateScalingProfile(ctx, uuid, want); err != nil {
		return diagFromError("Unable to update app scaling profile", err)
	}
	return nil
}

func appProjectVariablesStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	if plan.ProjectVariablesEnabled.IsNull() || plan.ProjectVariablesEnabled.IsUnknown() || plan.ProjectVariablesEnabled.Equal(state.ProjectVariablesEnabled) {
		return nil
	}
	if _, err := c.Vars.SetProjectVariablesEnabled(ctx, uuid, plan.ProjectVariablesEnabled.ValueBool()); err != nil {
		return diagFromError("Unable to update app project_variables_enabled", err)
	}
	return nil
}

func appProjectSecretFilesStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	if plan.ProjectSecretFilesEnabled.IsNull() || plan.ProjectSecretFilesEnabled.IsUnknown() || plan.ProjectSecretFilesEnabled.Equal(state.ProjectSecretFilesEnabled) {
		return nil
	}
	if _, err := c.Apps.SetProjectSecretFilesEnabled(ctx, uuid, plan.ProjectSecretFilesEnabled.ValueBool()); err != nil {
		return diagFromError("Unable to update app project_secret_files_enabled", err)
	}
	return nil
}

func (r *appResource) updateDeployment(ctx context.Context, timeout time.Duration, id string, plan, state appModel) (bool, diag.Diagnostics) {
	if plan.Deployment == nil {
		return false, nil
	}
	var prior deploymentModel
	if state.Deployment != nil {
		prior = *state.Deployment
	}
	want := deploymentUpdateRequest(*plan.Deployment)
	if state.Deployment != nil && reflect.DeepEqual(want, deploymentUpdateRequest(prior)) {
		return false, nil
	}
	if _, err := r.client.Apps.UpdateDeployment(ctx, id, want); err != nil {
		return false, diagFromError("Unable to update app deployment", err)
	}
	method := plan.Deployment.Method.ValueString()
	if !plan.DeployOnSourceChange.ValueBool() || !sourceChanged(*plan.Deployment, prior) || method == "git_push" || method == "kamal" {
		return false, nil
	}
	return true, r.deployApp(ctx, timeout, id)
}

func (r *appResource) deployApp(ctx context.Context, timeout time.Duration, id string) diag.Diagnostics {
	var diags diag.Diagnostics
	err := waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		a, err := r.client.Apps.Get(ctx, id)
		if err != nil {
			return false, err
		}
		if a.State == "blocked" {
			return false, fmt.Errorf("app %s is blocked and cannot be deployed", id)
		}
		return !appTransient(a.State), nil
	})
	if err != nil {
		diags.AddError("App did not become ready to deploy", err.Error())
		return diags
	}
	if _, err := r.client.Apps.Deploy(ctx, id, &lyngbak.DeployAppRequest{}); err != nil {
		return diagFromError("Unable to deploy app", err)
	}
	return nil
}

func createDeployMethod(plan appModel) string {
	if plan.Deployment == nil {
		return "git_push"
	}
	return plan.Deployment.Method.ValueString()
}

func deployOnCreate(plan appModel) bool {
	return createDeployMethod(plan) == "parent_image" && plan.DeployOnSourceChange.ValueBool()
}

func runsAfterCreate(plan appModel) bool {
	switch createDeployMethod(plan) {
	case "container_registry", "github", "public_git":
		return true
	}
	return deployOnCreate(plan)
}

func (r *appResource) dropInjectedSSHKeys(ctx context.Context, id string, plan appModel, created *lyngbak.App) diag.Diagnostics {
	if createDeployMethod(plan) != "kamal" || plan.Deployment.SSHKeys.IsNull() || plan.Deployment.SSHKeys.IsUnknown() || created.DeploymentConfig == nil {
		return nil
	}
	if slices.Equal(created.DeploymentConfig.SSHKeys, stringList(plan.Deployment.SSHKeys)) {
		return nil
	}
	if _, err := r.client.Apps.UpdateDeployment(ctx, id, deploymentUpdateRequest(*plan.Deployment)); err != nil {
		return diagFromError("Unable to update app deployment SSH keys", err)
	}
	return nil
}

type attrGetter interface {
	GetAttribute(ctx context.Context, p path.Path, target interface{}) diag.Diagnostics
}

func deploymentValue(ctx context.Context, src attrGetter, name string) (attr.Value, diag.Diagnostics) {
	p := path.Root("deployment").AtName(name)
	switch deploymentAttributes()[name].(type) {
	case schema.BoolAttribute:
		var v types.Bool
		diags := src.GetAttribute(ctx, p, &v)
		return v, diags
	case schema.ListAttribute:
		var v types.List
		diags := src.GetAttribute(ctx, p, &v)
		return v, diags
	default:
		var v types.String
		diags := src.GetAttribute(ctx, p, &v)
		return v, diags
	}
}

func unknownLike(v attr.Value) attr.Value {
	switch v.(type) {
	case types.Bool:
		return types.BoolUnknown()
	case types.List:
		return types.ListUnknown(types.StringType)
	}
	return types.StringUnknown()
}

func planNullWhenDisabled(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, block, flag string, dependants ...string) {
	root := path.Root(block)
	var enabled types.Bool
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, root.AtName(flag), &enabled)...)
	if enabled.IsNull() || enabled.IsUnknown() || enabled.ValueBool() {
		return
	}
	for _, name := range dependants {
		var v types.String
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName(name), &v)...)
		if v.IsNull() {
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, root.AtName(name), types.StringNull())...)
		}
	}
}

func (r *appResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	if !req.State.Raw.IsNull() {
		root := path.Root("deployment")
		var planMethod, stateMethod types.String
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, root.AtName("method"), &planMethod)...)
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, root.AtName("method"), &stateMethod)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if knownString(planMethod) && knownString(stateMethod) && !planMethod.Equal(stateMethod) {
			for name := range deploymentAttributes() {
				v, diags := deploymentValue(ctx, req.Config, name)
				resp.Diagnostics.Append(diags...)
				if v.IsNull() {
					resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, root.AtName(name), unknownLike(v))...)
				}
			}
		}
	}
	planNullWhenDisabled(ctx, req, resp, "scaling", "period_enabled", "scaling_start_time", "scaling_end_time")
	planNullWhenDisabled(ctx, req, resp, "deployment", "auto_deploy_enabled", "auto_deploy_branch")
	planInlineIDs(ctx, req, resp)
}

var deploymentBuildSettings = []string{"project_path", "run_command", "language", "build_command", "pre_deploy_command", "post_deploy_command", "use_dhi"}

var deploymentMethodAttributes = map[string][]string{
	"github":             append([]string{"repository", "branch", "auto_deploy_enabled", "auto_deploy_branch", "credential_id", "dockerfile_path", "build_context"}, deploymentBuildSettings...),
	"public_git":         append([]string{"repository_url", "branch", "dockerfile_path", "build_context", "credential_id"}, deploymentBuildSettings...),
	"container_registry": {"image_url", "tag", "credential_id", "command", "args"},
	"parent_image":       {"parent_app_id", "parent_image_auto_sync"},
	"kamal":              {"ssh_keys"},
	"git_push":           {"dockerfile_path", "build_context", "use_dhi"},
}

func (r *appResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateInlinePorts(ctx, req, resp)
	root := path.Root("deployment")
	var method types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName("method"), &method)...)
	if resp.Diagnostics.HasError() || !knownString(method) {
		return
	}
	allowed := map[string]bool{"method": true}
	for _, name := range deploymentMethodAttributes[method.ValueString()] {
		allowed[name] = true
	}
	for name := range deploymentAttributes() {
		v, diags := deploymentValue(ctx, req.Config, name)
		resp.Diagnostics.Append(diags...)
		if allowed[name] || v.IsNull() || v.IsUnknown() {
			continue
		}
		resp.Diagnostics.AddAttributeError(root.AtName(name), "Attribute not supported by the deployment method",
			fmt.Sprintf("deployment.%s is not used by the %q method; remove it.", name, method.ValueString()))
	}
	var branch types.String
	var auto types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName("auto_deploy_branch"), &branch)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName("auto_deploy_enabled"), &auto)...)
	if knownString(branch) && !auto.IsUnknown() && !auto.ValueBool() {
		resp.Diagnostics.AddAttributeError(root.AtName("auto_deploy_branch"), "auto_deploy_branch requires auto_deploy_enabled",
			"Set deployment.auto_deploy_enabled = true to use deployment.auto_deploy_branch.")
	}
}
