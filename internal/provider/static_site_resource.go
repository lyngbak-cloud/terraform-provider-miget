package provider

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure      = &staticSiteResource{}
	_ resource.ResourceWithImportState    = &staticSiteResource{}
	_ resource.ResourceWithMoveState      = &staticSiteResource{}
	_ resource.ResourceWithModifyPlan     = &staticSiteResource{}
	_ resource.ResourceWithValidateConfig = &staticSiteResource{}
)

type staticSiteResource struct {
	base
}

func newStaticSiteResource(providerType string) resource.Resource {
	return &staticSiteResource{base{providerType: providerType, suffix: "_static_site"}}
}

type staticDeploymentModel struct {
	SourceType        types.String `tfsdk:"source_type"`
	Repository        types.String `tfsdk:"repository"`
	Branch            types.String `tfsdk:"branch"`
	CredentialID      types.String `tfsdk:"credential_id"`
	AutoDeployEnabled types.Bool   `tfsdk:"auto_deploy_enabled"`
	AutoDeployBranch  types.String `tfsdk:"auto_deploy_branch"`
	Generator         types.String `tfsdk:"generator"`
	BuildCommand      types.String `tfsdk:"build_command"`
	OutputDir         types.String `tfsdk:"output_dir"`
	ProjectPath       types.String `tfsdk:"project_path"`
	SPAMode           types.Bool   `tfsdk:"spa_mode"`
}

type staticSiteModel struct {
	ID           types.String           `tfsdk:"id"`
	Name         types.String           `tfsdk:"name"`
	Label        types.String           `tfsdk:"label"`
	ProjectID    types.String           `tfsdk:"project_id"`
	Region       types.String           `tfsdk:"region"`
	Deployment   *staticDeploymentModel `tfsdk:"deployment"`
	BuildEnv     types.Map              `tfsdk:"build_env"`
	State        types.String           `tfsdk:"state"`
	URL          types.String           `tfsdk:"url"`
	BucketName   types.String           `tfsdk:"bucket_name"`
	GitSSHURL    types.String           `tfsdk:"git_ssh_url"`
	SFTPUsername types.String           `tfsdk:"sftp_username"`
	SFTPEndpoint types.String           `tfsdk:"sftp_endpoint"`
	Timeouts     timeouts.Value         `tfsdk:"timeouts"`
}

var staticSourceTypes = []string{"git_push", "github", "zip", "sftp"}

var staticBuildSettings = []string{"generator", "build_command", "output_dir", "project_path", "spa_mode"}

var staticSourceAttributes = map[string][]string{
	"github":   append([]string{"repository", "branch", "credential_id", "auto_deploy_enabled", "auto_deploy_branch"}, staticBuildSettings...),
	"git_push": staticBuildSettings,
	"zip":      {"spa_mode"},
	"sftp":     {"spa_mode"},
}

func staticDeploymentAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"source_type": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "Content source: `git_push` (push to the site's git remote, `git_ssh_url`), `github` (build from a GitHub repository), `zip` (upload a prebuilt zip archive) or `sftp` (upload over SFTP). The source cannot be changed; changing it replaces the site.",
			Validators:          []validator.String{stringvalidator.OneOf(staticSourceTypes...)},
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"repository":          optString("GitHub repository in `owner/repo` form (`github`); required for `github`."),
		"branch":              optString("Branch to build from (`github`). The API defaults it to `main`."),
		"credential_id":       optString("UUID of the stored GitHub App credentials (`github`)."),
		"auto_deploy_enabled": optBool("Rebuild and deploy on every push (`github`)."),
		"auto_deploy_branch":  optString("Branch that triggers auto-deploy (`github`); requires `auto_deploy_enabled = true`."),
		"generator":           optString("Static site generator, or `auto` to detect it (`github`, `git_push`). The API defaults it to `auto`."),
		"build_command":       optString("Overrides the generator's default build command (`github`, `git_push`)."),
		"output_dir":          optString("Overrides the generator's default output directory (`github`, `git_push`)."),
		"project_path":        optString("Subdirectory to build from, for monorepos (`github`, `git_push`)."),
		"spa_mode":            optBool("Rewrite unknown paths to `/index.html` for client-side routing. The API defaults it to `false`."),
	}
}

func staticSiteSchema() schema.Schema {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		MarkdownDescription: "Manages a Miget static site: content served from object storage, with no compute resource. The `deployment.source_type` decides how content arrives and cannot be changed. `zip` and `sftp` sites stay in state `assigned` until content is uploaded, which is outside Terraform; this resource only provisions them. For a `github` source the provider triggers a build after create and whenever the repository, branch, credentials or build settings change; `git_push` builds run on push.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Static site UUID.",
				PlanModifiers:       keep,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name the site is served under: lowercase letters, digits and single hyphens, starting with a letter, up to 40 characters. The API keeps it exactly (no suffix), so it must be unique across the platform. Changing it replaces the site.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{stringvalidator.RegexMatches(
					regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`),
					"must start with a lowercase letter and contain only lowercase letters, digits and single hyphens, not ending in a hyphen",
				), stringvalidator.LengthAtMost(40)},
			},
			"label": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Display label.",
			},
			"project_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the project the site belongs to. Changing it moves the site in place.",
			},
			"region": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Region code where the content is stored. The API defaults it to `eu`, currently the only supported region; serving is not region-bound. Changing it to another region replaces the site.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown(), requiresReplaceIfOtherRegion()},
			},
			"deployment": schema.SingleNestedAttribute{
				Required:            true,
				MarkdownDescription: "Content source and build configuration. Authoritative when set; removing an attribute from the block keeps its current value. Which attributes apply depends on `source_type`; setting one the source does not use is an error.",
				Attributes:          staticDeploymentAttributes(),
			},
			"build_env": schema.MapAttribute{
				Optional:            true,
				Sensitive:           true,
				ElementType:         types.StringType,
				MarkdownDescription: "Build-time environment variables, exposed to the build as `BUILD_VAR_<key>`. Authoritative when set: keys not listed are removed; removing the attribute leaves the variables on the site unchanged. Changes are applied in place and take effect on the next build.",
			},
			"state": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Site state: `pending` while provisioning, `assigned` once provisioned and waiting for content, `deploying` during a build or upload, `running` when live, or `failed`.",
			},
			"url": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Default public URL of the site.",
				PlanModifiers:       keep,
			},
			"bucket_name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Name of the object storage bucket holding the content. Populated once the site is provisioned.",
				PlanModifiers:       keep,
			},
			"git_ssh_url": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Git remote to push to (`git_push` source). Populated once the site is provisioned.",
				PlanModifiers:       keep,
			},
			"sftp_username": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "SFTP user name; the API returns it for every source and defaults it to the site name.",
				PlanModifiers:       keep,
			},
			"sftp_endpoint": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "SFTP endpoint in `user@host` form (`sftp` source).",
				PlanModifiers:       keep,
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *staticSiteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = staticSiteSchema()
}

func (r *staticSiteResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, staticSiteSchema(), 0)
}

func staticDeploymentFromAPI(c *lyngbak.StaticSiteConfigState) *staticDeploymentModel {
	return &staticDeploymentModel{
		SourceType:        types.StringValue(c.SourceType),
		Repository:        types.StringPointerValue(c.Repository),
		Branch:            types.StringPointerValue(c.Branch),
		CredentialID:      types.StringPointerValue(c.CredentialID),
		AutoDeployEnabled: types.BoolValue(c.AutoDeployEnabled),
		AutoDeployBranch:  types.StringPointerValue(c.AutoDeployBranch),
		Generator:         types.StringPointerValue(c.Generator),
		BuildCommand:      types.StringPointerValue(c.BuildCommand),
		OutputDir:         types.StringPointerValue(c.OutputDir),
		ProjectPath:       types.StringPointerValue(c.ProjectPath),
		SPAMode:           types.BoolValue(c.SPAMode),
	}
}

func (m *staticSiteModel) fill(s *lyngbak.StaticSite) {
	m.ID = types.StringValue(s.UUID)
	m.Name = types.StringValue(s.Name)
	m.Label = types.StringValue(s.Label)
	m.ProjectID = types.StringPointerValue(s.ProjectID)
	prior := m.Region
	m.Region = types.StringPointerValue(s.Region)
	if s.Region != nil {
		m.Region = keepRegion(prior, *s.Region)
	}
	m.State = types.StringValue(s.State)
	m.URL = types.StringPointerValue(s.URL)
	m.BucketName, m.GitSSHURL, m.SFTPUsername, m.SFTPEndpoint = types.StringNull(), types.StringNull(), types.StringNull(), types.StringNull()
	if c := s.DeploymentConfig; c != nil {
		m.Deployment = staticDeploymentFromAPI(c)
		m.BucketName = types.StringPointerValue(c.BucketName)
		m.GitSSHURL = types.StringPointerValue(c.GitSSHURL)
		m.SFTPUsername = types.StringPointerValue(c.SFTPUsername)
		m.SFTPEndpoint = types.StringPointerValue(c.SFTPEndpoint)
	}
}

func staticDeploymentCreateRequest(d *staticDeploymentModel) lyngbak.StaticSiteDeploymentConfigRequest {
	return lyngbak.StaticSiteDeploymentConfigRequest{
		SourceType:        d.SourceType.ValueString(),
		CredentialID:      d.CredentialID.ValueString(),
		Repository:        d.Repository.ValueString(),
		Branch:            d.Branch.ValueString(),
		AutoDeployEnabled: boolPtr(d.AutoDeployEnabled),
		AutoDeployBranch:  d.AutoDeployBranch.ValueString(),
		Generator:         d.Generator.ValueString(),
		BuildCommand:      d.BuildCommand.ValueString(),
		OutputDir:         d.OutputDir.ValueString(),
		ProjectPath:       d.ProjectPath.ValueString(),
		SPAMode:           boolPtr(d.SPAMode),
	}
}

func changedString(plan, state types.String) bool {
	return !plan.IsUnknown() && !plan.IsNull() && !plan.Equal(state)
}

func changedBool(plan, state types.Bool) bool {
	return !plan.IsUnknown() && !plan.IsNull() && !plan.Equal(state)
}

func changedStringPtr(plan, state types.String) *string {
	if !changedString(plan, state) {
		return nil
	}
	return stringPtr(plan)
}

func changedBoolPtr(plan, state types.Bool) *bool {
	if !changedBool(plan, state) {
		return nil
	}
	return boolPtr(plan)
}

func changedStringValue(plan, state types.String) string {
	if !changedString(plan, state) {
		return ""
	}
	return plan.ValueString()
}

func staticDeploymentUpdateRequest(plan, state staticDeploymentModel) *lyngbak.UpdateStaticSiteDeploymentRequest {
	return &lyngbak.UpdateStaticSiteDeploymentRequest{
		CredentialID:      changedStringValue(plan.CredentialID, state.CredentialID),
		Repository:        changedStringValue(plan.Repository, state.Repository),
		Branch:            changedStringValue(plan.Branch, state.Branch),
		AutoDeployEnabled: changedBoolPtr(plan.AutoDeployEnabled, state.AutoDeployEnabled),
		AutoDeployBranch:  changedStringPtr(plan.AutoDeployBranch, state.AutoDeployBranch),
		Generator:         changedStringValue(plan.Generator, state.Generator),
		BuildCommand:      changedStringPtr(plan.BuildCommand, state.BuildCommand),
		OutputDir:         changedStringPtr(plan.OutputDir, state.OutputDir),
		ProjectPath:       changedStringPtr(plan.ProjectPath, state.ProjectPath),
		SPAMode:           changedBoolPtr(plan.SPAMode, state.SPAMode),
	}
}

func staticSourceChanged(plan, state staticDeploymentModel) bool {
	for _, p := range [][2]types.String{
		{plan.Repository, state.Repository},
		{plan.Branch, state.Branch},
		{plan.CredentialID, state.CredentialID},
		{plan.Generator, state.Generator},
		{plan.BuildCommand, state.BuildCommand},
		{plan.OutputDir, state.OutputDir},
		{plan.ProjectPath, state.ProjectPath},
	} {
		if changedString(p[0], p[1]) {
			return true
		}
	}
	return false
}

func staticSiteReady(state string) bool {
	return state == "assigned" || state == "running"
}

func (r *staticSiteResource) waitSite(ctx context.Context, timeout time.Duration, id string, done func(*lyngbak.StaticSite) (bool, error)) error {
	return waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		s, err := r.client.StaticSites.Get(ctx, id)
		if err != nil {
			return false, err
		}
		if s.State == "failed" {
			return false, fmt.Errorf("static site %s entered state %q", id, s.State)
		}
		return done(s)
	})
}

func (r *staticSiteResource) waitReady(ctx context.Context, timeout time.Duration, id string) error {
	return r.waitSite(ctx, timeout, id, func(s *lyngbak.StaticSite) (bool, error) { return staticSiteReady(s.State), nil })
}

func (r *staticSiteResource) build(ctx context.Context, timeout time.Duration, id string) diag.Diagnostics {
	var diags diag.Diagnostics
	if err := r.waitReady(ctx, timeout, id); err != nil {
		diags.AddError("Static site did not become ready", err.Error())
		return diags
	}
	if _, err := r.client.StaticSites.Deploy(ctx, id, nil); err != nil {
		return diagFromError("Unable to deploy static site", err)
	}
	err := r.waitSite(ctx, timeout, id, func(s *lyngbak.StaticSite) (bool, error) {
		switch s.State {
		case "running":
			return true, nil
		case "deploying":
			return false, nil
		}
		return false, fmt.Errorf("static site %s left the build in state %q", id, s.State)
	})
	if err != nil {
		diags.AddError("Static site build did not finish", err.Error())
		return diags
	}
	var newest *lyngbak.Deployment
	err = waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		deployments, err := r.client.StaticSites.ListDeployments(ctx, id, nil)
		if err != nil {
			return false, err
		}
		newest = nil
		for i := range deployments {
			if newest == nil || deployments[i].CreatedAt.After(newest.CreatedAt) {
				newest = &deployments[i]
			}
		}
		return newest == nil || (newest.State != "pending" && newest.State != "running"), nil
	})
	if err != nil {
		return diagFromError("Unable to read static site deployments", err)
	}
	if newest == nil || newest.State != "completed" {
		state := "missing"
		if newest != nil {
			state = newest.State
		}
		diags.AddError("Static site build failed", fmt.Sprintf("the newest deployment of static site %s is %s, not completed; the site may still serve its previous content.", id, state))
	}
	return diags
}

func (r *staticSiteResource) syncBuildEnv(ctx context.Context, id string, want types.Map) diag.Diagnostics {
	if want.IsNull() || want.IsUnknown() {
		return nil
	}
	current, diags := r.buildEnv(ctx, id)
	if diags.HasError() {
		return diags
	}
	create, update, del := reconcileEnv(current, stringMap(want))
	for _, k := range del {
		if err := r.client.Vars.Delete(ctx, id, k); err != nil && !lyngbak.IsNotFound(err) {
			return diagFromUpdateError("Unable to delete build variable "+k, err)
		}
	}
	for _, k := range sortedKeys(update) {
		if err := r.client.Vars.Update(ctx, id, &lyngbak.UpdateAppVarRequest{Key: k, Value: update[k]}); err != nil {
			return diagFromUpdateError("Unable to update build variable "+k, err)
		}
	}
	for _, k := range sortedKeys(create) {
		if err := r.client.Vars.Create(ctx, id, k, create[k]); err != nil {
			return diagFromUpdateError("Unable to create build variable "+k, err)
		}
	}
	return nil
}

func (r *staticSiteResource) buildEnv(ctx context.Context, id string) (map[string]string, diag.Diagnostics) {
	vars, err := r.client.Vars.List(ctx, id)
	if err != nil {
		return nil, diagFromError("Unable to list build variables", err)
	}
	out := map[string]string{}
	for _, v := range vars {
		out[v.Key] = v.Value
	}
	return out, nil
}

func (r *staticSiteResource) readSite(ctx context.Context, id string, m *staticSiteModel, imported bool) (bool, diag.Diagnostics) {
	got, err := r.client.StaticSites.Get(ctx, id)
	if lyngbak.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, diagFromError("Unable to read static site", err)
	}
	m.fill(got)
	if m.BuildEnv.IsNull() && !imported {
		return false, nil
	}
	env, diags := r.buildEnv(ctx, id)
	if diags.HasError() {
		return false, diags
	}
	if len(env) > 0 || !m.BuildEnv.IsNull() {
		m.BuildEnv = mapFromStrings(env)
	}
	return false, nil
}

func (r *staticSiteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan staticSiteModel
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
	body := &lyngbak.CreateStaticSiteRequest{
		Label:            plan.Label.ValueString(),
		Name:             plan.Name.ValueString(),
		ProjectID:        plan.ProjectID.ValueString(),
		Region:           plan.Region.ValueString(),
		DeploymentConfig: staticDeploymentCreateRequest(plan.Deployment),
	}
	for _, k := range sortedKeys(stringMap(plan.BuildEnv)) {
		body.AppVarsAttributes = append(body.AppVarsAttributes, lyngbak.StaticSiteBuildVar{Key: k, Value: stringMap(plan.BuildEnv)[k]})
	}
	created, err := r.client.StaticSites.Create(ctx, body)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create static site", err)...)
		return
	}
	saved := plan
	saved.fill(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Deployment.SourceType.ValueString() == "github" {
		resp.Diagnostics.Append(r.build(ctx, timeout, created.UUID)...)
	} else if err := r.waitReady(ctx, timeout, created.UUID); err != nil {
		resp.Diagnostics.AddError("Static site did not finish provisioning", err.Error())
	}
	if resp.Diagnostics.HasError() {
		return
	}
	gone, diags := r.readSite(ctx, created.UUID, &plan, false)
	resp.Diagnostics.Append(diags...)
	if gone {
		resp.Diagnostics.AddError("Static site disappeared", fmt.Sprintf("static site %s was not found after create", created.UUID))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *staticSiteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state staticSiteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	imported, diags := takeImported(ctx, resp)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, diags := r.readSite(ctx, state.ID.ValueString(), &state, imported)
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

func (r *staticSiteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state staticSiteModel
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
	upd := &lyngbak.UpdateStaticSiteRequest{}
	if !plan.Label.Equal(state.Label) {
		upd.Label = plan.Label.ValueString()
	}
	if !plan.ProjectID.Equal(state.ProjectID) {
		upd.ProjectID = plan.ProjectID.ValueString()
	}
	if *upd != (lyngbak.UpdateStaticSiteRequest{}) {
		if _, err := r.client.StaticSites.Update(ctx, id, upd); err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to update static site", err)...)
			return
		}
	}
	resp.Diagnostics.Append(r.syncBuildEnv(ctx, id, plan.BuildEnv)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rebuild := false
	if want := staticDeploymentUpdateRequest(*plan.Deployment, *state.Deployment); *want != (lyngbak.UpdateStaticSiteDeploymentRequest{}) {
		if _, err := r.client.StaticSites.UpdateDeployment(ctx, id, want); err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to update static site deployment", err)...)
			return
		}
		rebuild = plan.Deployment.SourceType.ValueString() == "github" && staticSourceChanged(*plan.Deployment, *state.Deployment)
	}
	if rebuild {
		resp.Diagnostics.Append(r.build(ctx, timeout, id)...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	gone, diags := r.readSite(ctx, id, &plan, false)
	resp.Diagnostics.Append(diags...)
	if gone {
		resp.Diagnostics.AddError("Static site disappeared", fmt.Sprintf("static site %s was not found after update", id))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *staticSiteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state staticSiteModel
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
	if err := r.client.StaticSites.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete static site", err)...)
		return
	}
	err := waitGone(ctx, timeout, func(ctx context.Context) error {
		_, err := r.client.StaticSites.Get(ctx, id)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Static site was not deleted", err.Error())
	}
}

func staticDeploymentValue(ctx context.Context, src attrGetter, name string) (attr.Value, diag.Diagnostics) {
	p := path.Root("deployment").AtName(name)
	if _, ok := staticDeploymentAttributes()[name].(schema.BoolAttribute); ok {
		var v types.Bool
		diags := src.GetAttribute(ctx, p, &v)
		return v, diags
	}
	var v types.String
	diags := src.GetAttribute(ctx, p, &v)
	return v, diags
}

func (r *staticSiteResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	root := path.Root("deployment")
	var source types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName("source_type"), &source)...)
	if resp.Diagnostics.HasError() || !knownString(source) {
		return
	}
	method := source.ValueString()
	allowed := map[string]bool{"source_type": true}
	for _, name := range staticSourceAttributes[method] {
		allowed[name] = true
	}
	for name := range staticDeploymentAttributes() {
		v, diags := staticDeploymentValue(ctx, req.Config, name)
		resp.Diagnostics.Append(diags...)
		if allowed[name] || v.IsNull() || v.IsUnknown() {
			continue
		}
		resp.Diagnostics.AddAttributeError(root.AtName(name), "Attribute not supported by the source type",
			fmt.Sprintf("deployment.%s is not used by the %q source; remove it.", name, method))
	}
	var repository, branch types.String
	var auto types.Bool
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName("repository"), &repository)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName("auto_deploy_branch"), &branch)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, root.AtName("auto_deploy_enabled"), &auto)...)
	if method == "github" && repository.IsNull() {
		resp.Diagnostics.AddAttributeError(root.AtName("repository"), "Missing repository", "deployment.repository is required for the \"github\" source.")
	}
	if knownString(branch) && !auto.IsUnknown() && !auto.ValueBool() {
		resp.Diagnostics.AddAttributeError(root.AtName("auto_deploy_branch"), "auto_deploy_branch requires auto_deploy_enabled",
			"Set deployment.auto_deploy_enabled = true to use deployment.auto_deploy_branch.")
	}
}

func (r *staticSiteResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	planNullWhenDisabled(ctx, req, resp, "deployment", "auto_deploy_enabled", "auto_deploy_branch")
}
