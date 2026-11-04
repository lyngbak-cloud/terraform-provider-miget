package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure      = &stackResource{}
	_ resource.ResourceWithImportState    = &stackResource{}
	_ resource.ResourceWithMoveState      = &stackResource{}
	_ resource.ResourceWithModifyPlan     = &stackResource{}
	_ resource.ResourceWithValidateConfig = &stackResource{}
)

const stackCreatedKey = "stack_created"

type stackResource struct {
	base
}

func newStackResource(providerType string) resource.Resource {
	return &stackResource{base{providerType: providerType, suffix: "_stack"}}
}

type stackModel struct {
	ID                   types.String   `tfsdk:"id"`
	Name                 types.String   `tfsdk:"name"`
	Label                types.String   `tfsdk:"label"`
	RepositoryURL        types.String   `tfsdk:"repository_url"`
	Branch               types.String   `tfsdk:"branch"`
	ResourceID           types.String   `tfsdk:"resource_id"`
	ComposePath          types.String   `tfsdk:"compose_path"`
	ProjectID            types.String   `tfsdk:"project_id"`
	CredentialID         types.String   `tfsdk:"credential_id"`
	EnvVarOverrides      types.Map      `tfsdk:"env_var_overrides"`
	AutoDeployEnabled    types.Bool     `tfsdk:"auto_deploy_enabled"`
	DeployOnSourceChange types.Bool     `tfsdk:"deploy_on_source_change"`
	State                types.String   `tfsdk:"state"`
	Services             types.List     `tfsdk:"services"`
	Timeouts             timeouts.Value `tfsdk:"timeouts"`
}

var stackServiceType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"name":  types.StringType,
	"state": types.StringType,
}}

var (
	githubSlugPattern   = regexp.MustCompile(`github\.com[:/]([^/]+/[^/]+?)(?:\.git)?/?$`)
	repositoryURLFormat = regexp.MustCompile(`^https://[a-zA-Z0-9.-]+/[\w.-]+/[\w.-]+\.git$`)
)

func normalizeRepositoryURL(u string) string {
	u = strings.TrimSpace(u)
	u = strings.TrimSuffix(u, "/")
	u = strings.TrimSuffix(u, ".git")
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		host := rest
		tail := ""
		if j := strings.Index(rest, "/"); j >= 0 {
			host, tail = rest[:j], rest[j:]
		}
		u = strings.ToLower(u[:i]) + "://" + strings.ToLower(host) + tail
	}
	return u
}

func githubSlug(u string) string {
	m := githubSlugPattern.FindStringSubmatch(strings.TrimSpace(u))
	if m == nil {
		return ""
	}
	return m[1]
}

func stackSchema() schema.Schema {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		MarkdownDescription: "Manages a Miget stack: a Docker Compose application deployed from a git repository onto a compute resource. The compose file is analyzed server-side, its services become apps and add-ons in the project, and the first deployment is published on create. Create waits for that deployment to succeed. A failed redeploy leaves the stack on a failed deployment and the next plan can be empty; retry with `-replace` or by changing `branch`. A change of `branch` or `compose_path` redeploys the stack unless `deploy_on_source_change = false`. Deleting the stack deletes every app and service it runs, including their volumes.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Stack UUID.",
				PlanModifiers:       keep,
			},
			"name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Stack codename, derived by the API from the repository and made unique in the workspace.",
				PlanModifiers:       keep,
			},
			"label": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Display label. The API defaults it to the compose project name.",
				PlanModifiers:       keep,
			},
			"repository_url": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "HTTPS git repository URL, public and without credentials (for example `https://github.com/owner/repo`), or a `https://github.com/owner/repo` URL when `credential_id` is set. A trailing `.git` or `/` is ignored when comparing. Changing it replaces the stack, except for a stack with `credential_id`, where the repository is changed in place.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIf(stackRepositoryReplaces, "Replaces the stack when the repository changes and the stack has no stored git credential.", "Replaces the stack when the repository changes and the stack has no stored git credential.")},
			},
			"branch": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Git branch to deploy. Changing it is applied in place and redeploys the stack unless `deploy_on_source_change = false`.",
			},
			"resource_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the compute resource the stack runs on. Changing it replaces the stack.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"compose_path": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Path of the compose file or directory within the repository. The API defaults it to `.`. Changing it is applied in place and redeploys the stack unless `deploy_on_source_change = false`.",
				PlanModifiers:       keep,
			},
			"project_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the project the stack belongs to. Changing it moves the stack and everything it runs in place.",
			},
			"credential_id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "UUID of a stored GitHub credential for a private repository. Authoritative when set; omitting it keeps the stack's credential. Changing it replaces the stack.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplaceIfConfigured()},
			},
			"env_var_overrides": schema.MapAttribute{
				Optional:            true,
				Sensitive:           true,
				ElementType:         types.MapType{ElemType: types.StringType},
				MarkdownDescription: "Values for the compose file's required environment variables, as a map of compose service name to a map of variable name to value. The API applies them when the stack is created and never returns them. Adding or changing it on a stack this provider created is refused, because the API applies it at create only; replace the stack (`-replace`) to apply new values. On an imported stack the value is just recorded in state. A stack without this attribute fails to create when its compose file has required variables without a default.",
			},
			"auto_deploy_enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Redeploy on every push to `branch`. Supported only with `credential_id`; the API does not report it for public repositories.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseNonNullStateForUnknown()},
			},
			"deploy_on_source_change": schema.BoolAttribute{
				Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Redeploy the stack when `branch`, `compose_path` or the repository of a credentialed stack changes. Defaults to `true`.",
			},
			"state": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Stack state. Services are created asynchronously and their failures do not fail the deployment, so right after create `state` can still be `pending` and `services` empty. Values: `deploying` while a deployment is in progress, `running` when every service runs, `degraded`, `stopped`, `failed` or `pending`.",
			},
			"services": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Compose services of the stack, ordered by name. May be empty right after create, because services are created asynchronously.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":  schema.StringAttribute{Computed: true, MarkdownDescription: "Compose service name."},
					"state": schema.StringAttribute{Computed: true, MarkdownDescription: "Service state: `running`, `deploying`, `degraded`, `failed`, `stopped` or `pending`."},
				}},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func stackRepositoryReplaces(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	if req.StateValue.IsNull() || req.PlanValue.IsUnknown() {
		return
	}
	if normalizeRepositoryURL(req.PlanValue.ValueString()) == normalizeRepositoryURL(req.StateValue.ValueString()) {
		return
	}
	var credential types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("credential_id"), &credential)...)
	resp.RequiresReplace = credential.IsNull() || credential.IsUnknown() || credential.ValueString() == ""
}

func (r *stackResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = stackSchema()
}

func (r *stackResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, stackSchema(), 0)
}

func (m *stackModel) fill(s *lyngbak.Stack) {
	m.ID = types.StringValue(s.UUID)
	m.Name = types.StringValue(s.Name)
	m.Label = types.StringValue(s.Label)
	m.State = types.StringValue(s.State)
	m.ProjectID = types.StringPointerValue(s.ProjectID)
	m.ComposePath = types.StringPointerValue(s.ComposePath)
	if s.Miget != nil {
		m.ResourceID = types.StringValue(s.Miget.UUID)
	}
	if c := s.DeploymentConfig; c != nil {
		m.Branch = types.StringPointerValue(c.Branch)
		if c.RepositoryURL != nil && (m.RepositoryURL.IsNull() || normalizeRepositoryURL(m.RepositoryURL.ValueString()) != normalizeRepositoryURL(*c.RepositoryURL)) {
			m.RepositoryURL = types.StringValue(*c.RepositoryURL)
		}
		m.AutoDeployEnabled = types.BoolPointerValue(c.AutoDeployEnabled)
		m.CredentialID = types.StringNull()
		if c.CredentialID != nil && *c.CredentialID != "" {
			m.CredentialID = types.StringValue(*c.CredentialID)
		}
	}
	if m.DeployOnSourceChange.IsNull() {
		m.DeployOnSourceChange = types.BoolValue(true)
	}
	items := make([]lyngbak.StackItem, len(s.Services))
	copy(items, s.Services)
	sort.Slice(items, func(i, j int) bool { return items[i].ComposeServiceName < items[j].ComposeServiceName })
	elems := make([]attr.Value, 0, len(items))
	for _, it := range items {
		elems = append(elems, types.ObjectValueMust(stackServiceType.AttrTypes, map[string]attr.Value{
			"name":  types.StringValue(it.ComposeServiceName),
			"state": types.StringValue(it.Status),
		}))
	}
	m.Services = types.ListValueMust(stackServiceType, elems)
}

func stackEnvOverrides(m types.Map) map[string]map[string]string {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	out := map[string]map[string]string{}
	for svc, v := range m.Elements() {
		out[svc] = stringMap(v.(types.Map))
	}
	return out
}

func stackDeploymentInFlight(state string) bool {
	switch state {
	case "pending", "validating", "publishing", "building":
		return true
	}
	return false
}

func newestStackDeployment(deployments []lyngbak.StackDeployment) *lyngbak.StackDeployment {
	var newest *lyngbak.StackDeployment
	for i := range deployments {
		if newest == nil || deployments[i].CreatedAt.After(newest.CreatedAt) {
			newest = &deployments[i]
		}
	}
	return newest
}

func (r *stackResource) newestDeploymentID(ctx context.Context, id string) (string, diag.Diagnostics) {
	deployments, err := r.client.Stacks.ListDeployments(ctx, id)
	if err != nil {
		return "", diagFromError("Unable to list stack deployments", err)
	}
	if n := newestStackDeployment(deployments); n != nil {
		return n.UUID, nil
	}
	return "", nil
}

func (r *stackResource) waitDeployment(ctx context.Context, timeout time.Duration, id, previous string) diag.Diagnostics {
	var newest *lyngbak.StackDeployment
	err := waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		deployments, err := r.client.Stacks.ListDeployments(ctx, id)
		if err != nil {
			return false, err
		}
		newest = newestStackDeployment(deployments)
		if newest == nil || newest.UUID == previous {
			return false, nil
		}
		return !stackDeploymentInFlight(newest.State), nil
	})
	if err != nil {
		return diagFromError("Unable to wait for stack deployment", err)
	}
	if newest.State != "succeeded" {
		var diags diag.Diagnostics
		detail := fmt.Sprintf("the newest deployment of stack %s is %s, not succeeded.", id, newest.State)
		if len(newest.ValidationErrors) > 0 && string(newest.ValidationErrors) != "null" {
			var msgs []string
			if json.Unmarshal(newest.ValidationErrors, &msgs) == nil && len(msgs) > 0 {
				detail += " " + strings.Join(msgs, "; ")
			} else {
				detail += " " + string(newest.ValidationErrors)
			}
		}
		diags.AddError("Stack deployment failed", detail)
		return diags
	}
	return nil
}

func (r *stackResource) readStack(ctx context.Context, id string, m *stackModel) (bool, diag.Diagnostics) {
	got, err := r.client.Stacks.Get(ctx, id)
	if lyngbak.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, diagFromError("Unable to read stack", err)
	}
	m.fill(got)
	return false, nil
}

func (r *stackResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan stackModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body := &lyngbak.CreateStackRequest{
		RepositoryURL:   plan.RepositoryURL.ValueString(),
		Branch:          plan.Branch.ValueString(),
		ResourceID:      plan.ResourceID.ValueString(),
		ProjectID:       plan.ProjectID.ValueString(),
		EnvVarOverrides: stackEnvOverrides(plan.EnvVarOverrides),
	}
	if knownString(plan.ComposePath) {
		body.ComposePath = plan.ComposePath.ValueString()
	}
	if knownString(plan.CredentialID) {
		body.CredentialID = plan.CredentialID.ValueString()
	}
	if knownString(plan.Label) {
		body.Label = plan.Label.ValueString()
	}
	created, err := r.client.Stacks.Create(ctx, body)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create stack", err)...)
		return
	}
	saved := plan
	saved.fill(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, stackCreatedKey, []byte("1"))...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := created.UUID
	resp.Diagnostics.Append(r.waitDeployment(ctx, timeout, id, "")...)
	if resp.Diagnostics.HasError() {
		return
	}
	if want := changedBoolPtr(plan.AutoDeployEnabled, types.BoolValue(false)); want != nil && *want {
		if _, err := r.client.Stacks.UpdateDeployment(ctx, id, &lyngbak.UpdateStackDeploymentRequest{AutoDeployEnabled: want}); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to enable stack auto deploy", err)...)
			return
		}
	}
	gone, diags := r.readStack(ctx, id, &plan)
	resp.Diagnostics.Append(diags...)
	if gone {
		resp.Diagnostics.AddError("Stack disappeared", fmt.Sprintf("stack %s was not found after create", id))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *stackResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state stackModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, diags := r.readStack(ctx, state.ID.ValueString(), &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *stackResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state stackModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := state.ID.ValueString()
	upd := &lyngbak.UpdateStackRequest{
		Label:       changedStringPtr(plan.Label, state.Label),
		ComposePath: changedStringPtr(plan.ComposePath, state.ComposePath),
		ProjectID:   changedStringPtr(plan.ProjectID, state.ProjectID),
	}
	if *upd != (lyngbak.UpdateStackRequest{}) {
		if _, err := r.client.Stacks.Update(ctx, id, upd); err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to update stack", err)...)
			return
		}
	}
	dep := &lyngbak.UpdateStackDeploymentRequest{
		Branch:            changedStringPtr(plan.Branch, state.Branch),
		AutoDeployEnabled: changedBoolPtr(plan.AutoDeployEnabled, state.AutoDeployEnabled),
	}
	repoChanged := normalizeRepositoryURL(plan.RepositoryURL.ValueString()) != normalizeRepositoryURL(state.RepositoryURL.ValueString())
	if repoChanged {
		dep.Repository = lyngbak.Ptr(githubSlug(plan.RepositoryURL.ValueString()))
	}
	if *dep != (lyngbak.UpdateStackDeploymentRequest{}) {
		if _, err := r.client.Stacks.UpdateDeployment(ctx, id, dep); err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to update stack deployment", err)...)
			return
		}
	}
	if plan.DeployOnSourceChange.ValueBool() && (upd.ComposePath != nil || dep.Branch != nil || repoChanged) {
		previous, diags := r.newestDeploymentID(ctx, id)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if _, err := r.client.Stacks.Deploy(ctx, id, &lyngbak.DeployStackRequest{}); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to deploy stack", err)...)
			return
		}
		resp.Diagnostics.Append(r.waitDeployment(ctx, timeout, id, previous)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	gone, diags := r.readStack(ctx, id, &plan)
	resp.Diagnostics.Append(diags...)
	if gone {
		resp.Diagnostics.AddError("Stack disappeared", fmt.Sprintf("stack %s was not found after update", id))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *stackResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state stackModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if err := r.client.Stacks.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete stack", err)...)
		return
	}
	err := waitGone(ctx, timeout, func(ctx context.Context) error {
		_, err := r.client.Stacks.Get(ctx, id)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Stack was not deleted", err.Error())
	}
}

func (r *stackResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var url, credential types.String
	var auto types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("repository_url"), &url)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credential_id"), &credential)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("auto_deploy_enabled"), &auto)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if knownString(url) {
		n := normalizeRepositoryURL(url.ValueString())
		if !repositoryURLFormat.MatchString(n + ".git") {
			resp.Diagnostics.AddAttributeError(path.Root("repository_url"), "Invalid repository URL",
				"repository_url must be an HTTPS git URL such as https://github.com/owner/repo, without credentials.")
		} else if credential.ValueString() != "" && githubSlug(n) == "" {
			resp.Diagnostics.AddAttributeError(path.Root("repository_url"), "Invalid repository URL",
				"With credential_id, repository_url must be a https://github.com/owner/repo URL.")
		}
	}
	if !auto.IsNull() && !auto.IsUnknown() && credential.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("auto_deploy_enabled"), "auto_deploy_enabled requires credential_id",
			"The API supports auto deploy only for stacks that use a stored git credential.")
	}
}

func (r *stackResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var configured, stored types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credential_id"), &configured)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("credential_id"), &stored)...)
	}
	if configured.IsNull() && stored.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("credential_id"), types.StringNull())...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("auto_deploy_enabled"), types.BoolNull())...)
	}
	if req.State.Raw.IsNull() || stackReplaces(ctx, req) {
		return
	}
	var plan, state types.Map
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("env_var_overrides"), &plan)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("env_var_overrides"), &state)...)
	if resp.Diagnostics.HasError() || plan.IsNull() || !stackOverridesKnown(plan) || plan.Equal(state) {
		return
	}
	if state.IsNull() {
		created, diags := req.Private.GetKey(ctx, stackCreatedKey)
		resp.Diagnostics.Append(diags...)
		if len(created) == 0 {
			return
		}
	}
	resp.Diagnostics.AddAttributeError(path.Root("env_var_overrides"), "env_var_overrides cannot change after create",
		"The API applies env_var_overrides only when the stack is created. Revert the change, or replace the stack with -replace to apply new values.")
}

func stackOverridesKnown(m types.Map) bool {
	if m.IsUnknown() {
		return false
	}
	for _, v := range m.Elements() {
		inner, ok := v.(types.Map)
		if !ok || inner.IsUnknown() {
			return false
		}
		for _, e := range inner.Elements() {
			if e.IsUnknown() {
				return false
			}
		}
	}
	return true
}

func stackReplaces(ctx context.Context, req resource.ModifyPlanRequest) bool {
	var plan, state, configured types.String
	for _, name := range []string{"resource_id", "credential_id"} {
		p := path.Root(name)
		_ = req.Plan.GetAttribute(ctx, p, &plan)
		_ = req.State.GetAttribute(ctx, p, &state)
		_ = req.Config.GetAttribute(ctx, p, &configured)
		if name == "credential_id" && configured.IsNull() {
			continue
		}
		if !plan.IsUnknown() && !plan.Equal(state) {
			return true
		}
	}
	var url, stored, credential types.String
	_ = req.Plan.GetAttribute(ctx, path.Root("repository_url"), &url)
	_ = req.State.GetAttribute(ctx, path.Root("repository_url"), &stored)
	_ = req.State.GetAttribute(ctx, path.Root("credential_id"), &credential)
	if url.IsUnknown() || normalizeRepositoryURL(url.ValueString()) == normalizeRepositoryURL(stored.ValueString()) {
		return false
	}
	return credential.IsNull() || credential.ValueString() == ""
}
