package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure      = &appPreviewEnvironmentsResource{}
	_ resource.ResourceWithImportState    = &appPreviewEnvironmentsResource{}
	_ resource.ResourceWithMoveState      = &appPreviewEnvironmentsResource{}
	_ resource.ResourceWithModifyPlan     = &appPreviewEnvironmentsResource{}
	_ resource.ResourceWithValidateConfig = &appPreviewEnvironmentsResource{}
)

type appPreviewEnvironmentsResource struct {
	base
}

func newAppPreviewEnvironmentsResource(providerType string) resource.Resource {
	return &appPreviewEnvironmentsResource{base{providerType: providerType, suffix: "_app_preview_environments"}}
}

type appPreviewEnvironmentsModel struct {
	ID                    types.String `tfsdk:"id"`
	AppID                 types.String `tfsdk:"app_id"`
	Enabled               types.Bool   `tfsdk:"enabled"`
	ResourceMode          types.String `tfsdk:"resource_mode"`
	ResourceID            types.String `tfsdk:"resource_id"`
	ProjectID             types.String `tfsdk:"project_id"`
	TriggerMode           types.String `tfsdk:"trigger_mode"`
	TriggerFilter         types.String `tfsdk:"trigger_filter"`
	TriggerLabel          types.String `tfsdk:"trigger_label"`
	BranchPattern         types.String `tfsdk:"branch_pattern"`
	PRNamePattern         types.String `tfsdk:"pr_name_pattern"`
	AutoDeployOnPush      types.Bool   `tfsdk:"auto_deploy_on_push"`
	CleanupOnPRMerge      types.Bool   `tfsdk:"cleanup_on_pr_merge"`
	CleanupOnPRClose      types.Bool   `tfsdk:"cleanup_on_pr_close"`
	CleanupOnBranchDelete types.Bool   `tfsdk:"cleanup_on_branch_delete"`
	CleanupOnInactivity   types.Bool   `tfsdk:"cleanup_on_inactivity"`
	InactivityDays        types.Int64  `tfsdk:"inactivity_days"`
	RetentionDays         types.Int64  `tfsdk:"retention_days"`
	RetentionMode         types.String `tfsdk:"retention_mode"`
	CommentOnGithub       types.Bool   `tfsdk:"comment_on_github"`
	CloneVariables        types.Bool   `tfsdk:"clone_variables"`
	CloneSecretFiles      types.Bool   `tfsdk:"clone_secret_files"`
	CloneSecurity         types.Bool   `tfsdk:"clone_security"`
}

func previewString(desc string, values ...string) schema.StringAttribute {
	a := schema.StringAttribute{
		Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	if len(values) > 0 {
		a.Validators = []validator.String{stringvalidator.OneOf(values...)}
	}
	return a
}

func previewBool(desc string) schema.BoolAttribute {
	return schema.BoolAttribute{
		Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
	}
}

func previewInt64(desc string) schema.Int64Attribute {
	return schema.Int64Attribute{
		Optional: true, Computed: true, MarkdownDescription: desc,
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
	}
}

func appPreviewEnvironmentsSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages the preview environment configuration of an app: what triggers a preview environment, where it runs, what is cloned into it and when it is cleaned up. The configuration is a singleton per app that the API never deletes; destroying this resource sets `enabled = false` and leaves the rest of the configuration in place. Preview environments only work for apps deployed with the `github` method, and are not available for stack-managed apps. Importing uses the app UUID.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "App UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"app_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the app. Changing it replaces the configuration.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"enabled":       previewBool("Create preview environments for this app. The API defaults it to `false`."),
			"resource_mode": previewString("Where preview environments run: `parent` reuses the app's resource, `existing` runs them on `resource_id`. The API defaults it to `parent`.", "parent", "existing"),
			"resource_id": schema.StringAttribute{
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				MarkdownDescription: "UUID of the resource preview environments run on. Required when `resource_mode` is `existing`. While enabled, the resource must accept the target project.",
			},
			"project_id": schema.StringAttribute{
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				MarkdownDescription: "UUID of the project preview environments land in. Omit to follow the parent app.",
			},
			"trigger_mode":   previewString("What creates a preview environment: `pull_request` (one per pull request) or `every_branch` (one per pushed branch). The API defaults it to `pull_request`.", "pull_request", "every_branch"),
			"trigger_filter": previewString("Which pull requests qualify: `auto` (all non-draft), `label`, `branch_pattern` or `pr_name_pattern`. The API defaults it to `auto`.", "auto", "label", "branch_pattern", "pr_name_pattern"),
			"trigger_label": schema.StringAttribute{
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				MarkdownDescription: "Pull request label that triggers creation. Required when `trigger_filter` is `label`.",
			},
			"branch_pattern": schema.StringAttribute{
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				MarkdownDescription: "Glob matched against the branch name, such as `feature/*`. Required when `trigger_filter` is `branch_pattern`; also filters branches in `every_branch` mode.",
			},
			"pr_name_pattern": schema.StringAttribute{
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				MarkdownDescription: "Glob matched against the pull request title, such as `feat:*`. Required when `trigger_filter` is `pr_name_pattern`.",
			},
			"auto_deploy_on_push":      previewBool("Redeploy on every push to the tracked branch. The API defaults it to `true`."),
			"cleanup_on_pr_merge":      previewBool("Destroy the preview environment when the pull request is merged. The API defaults it to `true`."),
			"cleanup_on_pr_close":      previewBool("Destroy the preview environment when the pull request is closed unmerged. The API defaults it to `false`."),
			"cleanup_on_branch_delete": previewBool("Destroy the preview environment when its branch is deleted. The API defaults it to `false`."),
			"cleanup_on_inactivity":    previewBool("Destroy the preview environment after `inactivity_days` without a commit. The API defaults it to `false`."),
			"inactivity_days":          previewInt64("Days without a commit before inactivity cleanup. The API defaults it to `14`."),
			"retention_days":           previewInt64("Days a preview environment is kept before it expires. The API defaults it to `7`."),
			"retention_mode":           previewString("When the retention period starts: `after_pr_close` or `from_creation`. The API defaults it to `after_pr_close`.", "after_pr_close", "from_creation"),
			"comment_on_github":        previewBool("Post the preview environment URL as a pull request comment. The API defaults it to `true` and forces it off in `every_branch` mode, where it is `false` unless you leave it unset."),
			"clone_variables":          previewBool("Copy the parent app's environment variables into preview environments. The API defaults it to `true`."),
			"clone_secret_files":       previewBool("Copy the parent app's secret files into preview environments. The API defaults it to `true`."),
			"clone_security":           previewBool("Copy the parent app's security settings into preview environments. The API defaults it to `true`. Add-on and cron job cloning is not managed here and keeps its server-side value."),
		},
	}
}

func (r *appPreviewEnvironmentsResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appPreviewEnvironmentsSchema()
}

func (r *appPreviewEnvironmentsResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appPreviewEnvironmentsSchema(), 0)
}

func (m *appPreviewEnvironmentsModel) fill(c *lyngbak.PreviewEnvironmentConfig) {
	m.Enabled = types.BoolValue(c.Enabled)
	m.ResourceMode = types.StringValue(c.ResourceMode)
	m.ResourceID = emptyAsNull(c.ResourceID)
	m.ProjectID = emptyAsNull(c.ProjectID)
	m.TriggerMode = types.StringValue(c.TriggerMode)
	m.TriggerFilter = types.StringValue(c.TriggerFilter)
	m.TriggerLabel = emptyAsNull(c.TriggerLabel)
	m.BranchPattern = emptyAsNull(c.BranchPattern)
	m.PRNamePattern = emptyAsNull(c.PRNamePattern)
	m.AutoDeployOnPush = types.BoolValue(c.AutoDeployOnPush)
	m.CleanupOnPRMerge = types.BoolValue(c.CleanupOnPRMerge)
	m.CleanupOnPRClose = types.BoolValue(c.CleanupOnPRClose)
	m.CleanupOnBranchDelete = types.BoolValue(c.CleanupOnBranchDelete)
	m.CleanupOnInactivity = types.BoolValue(c.CleanupOnInactivity)
	m.InactivityDays = types.Int64Value(c.InactivityDays)
	m.RetentionDays = types.Int64Value(c.RetentionDays)
	m.RetentionMode = types.StringValue(c.RetentionMode)
	m.CommentOnGithub = types.BoolValue(c.CommentOnGithub)
	m.CloneVariables = types.BoolValue(cloneFlag(c.CloneSettings, "clone_variables"))
	m.CloneSecretFiles = types.BoolValue(cloneFlag(c.CloneSettings, "clone_secret_files"))
	m.CloneSecurity = types.BoolValue(cloneFlag(c.CloneSettings, "clone_security"))
}

func emptyAsNull(v *string) types.String {
	if v == nil || *v == "" {
		return types.StringNull()
	}
	return types.StringValue(*v)
}

func cloneFlag(settings map[string]any, key string) bool {
	v, ok := settings[key].(bool)
	return !ok || v
}

func clearableString(plan, state types.String) *string {
	if plan.IsUnknown() {
		return nil
	}
	if plan.IsNull() {
		if state.IsNull() || state.IsUnknown() {
			return nil
		}
		return lyngbak.Ptr("")
	}
	return lyngbak.Ptr(plan.ValueString())
}

func cloneSettings(current *lyngbak.PreviewEnvironmentConfig, plan, state appPreviewEnvironmentsModel) map[string]any {
	flags := []struct {
		key         string
		plan, state types.Bool
	}{
		{"clone_variables", plan.CloneVariables, state.CloneVariables},
		{"clone_secret_files", plan.CloneSecretFiles, state.CloneSecretFiles},
		{"clone_security", plan.CloneSecurity, state.CloneSecurity},
	}
	changes := map[string]any{}
	for _, f := range flags {
		if changedBool(f.plan, f.state) {
			changes[f.key] = f.plan.ValueBool()
		}
	}
	if len(changes) == 0 {
		return nil
	}
	out := map[string]any{}
	if current != nil {
		for k, v := range current.CloneSettings {
			out[k] = v
		}
	}
	for k, v := range changes {
		out[k] = v
	}
	return out
}

func previewRequest(plan, state appPreviewEnvironmentsModel) *lyngbak.UpdatePreviewEnvironmentConfigRequest {
	return &lyngbak.UpdatePreviewEnvironmentConfigRequest{
		Enabled:               boolPtr(plan.Enabled),
		ResourceMode:          plan.ResourceMode.ValueString(),
		ResourceID:            clearableString(plan.ResourceID, state.ResourceID),
		ProjectID:             clearableString(plan.ProjectID, state.ProjectID),
		TriggerMode:           plan.TriggerMode.ValueString(),
		TriggerFilter:         plan.TriggerFilter.ValueString(),
		TriggerLabel:          clearableString(plan.TriggerLabel, state.TriggerLabel),
		BranchPattern:         clearableString(plan.BranchPattern, state.BranchPattern),
		PRNamePattern:         clearableString(plan.PRNamePattern, state.PRNamePattern),
		AutoDeployOnPush:      boolPtr(plan.AutoDeployOnPush),
		CleanupOnPRMerge:      boolPtr(plan.CleanupOnPRMerge),
		CleanupOnPRClose:      boolPtr(plan.CleanupOnPRClose),
		CleanupOnBranchDelete: boolPtr(plan.CleanupOnBranchDelete),
		CleanupOnInactivity:   boolPtr(plan.CleanupOnInactivity),
		InactivityDays:        int64Ptr(plan.InactivityDays),
		RetentionDays:         int64Ptr(plan.RetentionDays),
		RetentionMode:         plan.RetentionMode.ValueString(),
		CommentOnGithub:       boolPtr(plan.CommentOnGithub),
	}
}

func (r *appPreviewEnvironmentsResource) apply(ctx context.Context, plan, state appPreviewEnvironmentsModel, current *lyngbak.PreviewEnvironmentConfig) (*lyngbak.PreviewEnvironmentConfig, error) {
	req := previewRequest(plan, state)
	req.CloneSettings = cloneSettings(current, plan, state)
	return r.client.PreviewEnvironments.UpdateConfig(ctx, plan.AppID.ValueString(), req)
}

func (r *appPreviewEnvironmentsResource) currentConfig(ctx context.Context, appID string) (*lyngbak.PreviewEnvironmentConfig, error) {
	current, err := r.client.PreviewEnvironments.GetConfig(ctx, appID)
	if lyngbak.IsNotFound(err) {
		return nil, nil
	}
	return current, err
}

func (r *appPreviewEnvironmentsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appPreviewEnvironmentsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.currentConfig(ctx, plan.AppID.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read preview environment configuration", err)...)
		return
	}
	var existing appPreviewEnvironmentsModel
	if current != nil {
		existing.fill(current)
	}
	got, err := r.apply(ctx, plan, existing, current)
	if lyngbak.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to configure preview environments",
			fmt.Sprintf("App %q not found, or the resource or project UUID does not exist: %v", plan.AppID.ValueString(), err))
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to configure preview environments", err)...)
		return
	}
	plan.ID = plan.AppID
	plan.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appPreviewEnvironmentsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appPreviewEnvironmentsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.PreviewEnvironments.GetConfig(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read preview environment configuration", err)...)
		return
	}
	state.AppID = state.ID
	state.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *appPreviewEnvironmentsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appPreviewEnvironmentsModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.currentConfig(ctx, plan.AppID.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagFromUpdateError("Unable to read preview environment configuration", err)...)
		return
	}
	got, err := r.apply(ctx, plan, state, current)
	if err != nil {
		resp.Diagnostics.Append(diagFromUpdateError("Unable to update preview environment configuration", err)...)
		return
	}
	plan.ID = state.ID
	plan.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appPreviewEnvironmentsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appPreviewEnvironmentsModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.PreviewEnvironments.UpdateConfig(ctx, state.ID.ValueString(), &lyngbak.UpdatePreviewEnvironmentConfigRequest{Enabled: lyngbak.Ptr(false)})
	if err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to disable preview environments", err)...)
	}
}

func (r *appPreviewEnvironmentsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var mode, filter, resourceID, label, branch, title types.String
	for name, target := range map[string]any{
		"resource_mode": &mode, "trigger_filter": &filter, "resource_id": &resourceID,
		"trigger_label": &label, "branch_pattern": &branch, "pr_name_pattern": &title,
	} {
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(name), target)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if knownString(mode) && mode.ValueString() == "existing" && resourceID.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("resource_id"), "Missing resource_id", "resource_id is required when resource_mode is \"existing\".")
	}
	required := map[string]types.String{"label": label, "branch_pattern": branch, "pr_name_pattern": title}
	attrs := map[string]string{"label": "trigger_label", "branch_pattern": "branch_pattern", "pr_name_pattern": "pr_name_pattern"}
	if knownString(filter) {
		if v, ok := required[filter.ValueString()]; ok && v.IsNull() {
			name := attrs[filter.ValueString()]
			resp.Diagnostics.AddAttributeError(path.Root(name), "Missing "+name, fmt.Sprintf("%s is required when trigger_filter is %q.", name, filter.ValueString()))
		}
	}
}

func (r *appPreviewEnvironmentsResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var mode types.String
	var comment types.Bool
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("trigger_mode"), &mode)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("comment_on_github"), &comment)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !knownString(mode) || mode.ValueString() != "every_branch" {
		return
	}
	if comment.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("comment_on_github"), types.BoolValue(false))...)
		return
	}
	if !comment.IsUnknown() && comment.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("comment_on_github"), "comment_on_github is forced off",
			"The API disables pull request comments in every_branch mode; remove comment_on_github or set it to false.")
	}
}
