package provider

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure      = &appResource{}
	_ resource.ResourceWithImportState    = &appResource{}
	_ resource.ResourceWithMoveState      = &appResource{}
	_ resource.ResourceWithModifyPlan     = &appResource{}
	_ resource.ResourceWithValidateConfig = &appResource{}
)

type appResource struct {
	base
}

func newAppResource(providerType string) resource.Resource {
	return &appResource{base{providerType: providerType, suffix: "_app"}}
}

type appStep func(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics

var appUpdateSteps = []appStep{
	appAllowConnectionsStep,
	appBasicAuthStep,
	appHealthCheckStep,
	appScalingStep,
	appProjectVariablesStep,
	appProjectSecretFilesStep,
	appEnvStep,
	appSecretFilesStep,
	appPortsStep,
	appDomainsStep,
	appCronjobsStep,
}

func appAllowConnectionsStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	if plan.AllowConnections.IsNull() || plan.AllowConnections.IsUnknown() || plan.AllowConnections.Equal(state.AllowConnections) {
		return nil
	}
	_, err := c.Apps.UpdateSecurity(ctx, uuid, &lyngbak.UpdateAppSecurityRequest{AllowConnections: lyngbak.Ptr(plan.AllowConnections.ValueBool())})
	if err != nil {
		return diagFromError("Unable to update app allow_connections", err)
	}
	return nil
}

func appSchema() schema.Schema {
	useState := []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()}
	s := schema.Schema{
		MarkdownDescription: "Manages a Miget app running on a compute resource. The app must listen on port 5000, which receives public traffic.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "App UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"service_name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Service name: lowercase letters, digits and hyphens, starting with a letter or digit. The API appends a random suffix to form `name`. Changing it replaces the app.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{stringvalidator.RegexMatches(
					regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`),
					"must contain only lowercase letters, digits and hyphens, and start with a letter or digit",
				)},
			},
			"name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Full app name assigned by the API: `service_name` plus a random suffix.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"label": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Display label.",
			},
			"project_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the project the app belongs to. Changing it moves the app in place.",
			},
			"resource_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the compute resource the app runs on. Changing it replaces the app.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"builder": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("auto"),
				MarkdownDescription: "Build strategy: `auto`, `dockerfile` or `custom`. Defaults to `auto`.",
				Validators:          []validator.String{stringvalidator.OneOf("auto", "dockerfile", "custom")},
			},
			"ram_size": schema.Float64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "RAM per instance, in MiB. Defaults to the API's choice when omitted.",
				PlanModifiers:       []planmodifier.Float64{float64planmodifier.UseStateForUnknown()},
			},
			"cpu_size": schema.Float64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "CPU per instance, in cores. Defaults to the API's choice when omitted.",
				PlanModifiers:       []planmodifier.Float64{float64planmodifier.UseStateForUnknown()},
			},
			"private_access": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Restrict the app to private access only, with no public ingress.",
				PlanModifiers:       useState,
			},
			"manage_dns_records": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Manage DNS records for custom domains automatically.",
				PlanModifiers:       useState,
			},
			"maintenance": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Maintenance mode: visitors see a maintenance page.",
				PlanModifiers:       useState,
			},
			"allow_connections": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Allow other apps on the same compute resource to connect to this app over the internal network.",
				PlanModifiers:       useState,
			},
			"running": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "Whether the app should be running. Setting it to `false` stops the app; setting it back to `true` starts it. Defaults to `true`.",
			},
			"state": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "App state, for example `assigned`, `started` or `stopped`.",
			},
			"internal_url": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Internal service URL (`host:port`) for app-to-app connections.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"public_url": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Platform-assigned public URL.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"region_code": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Region code of the compute resource.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"wait_for_running": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: "Wait on create and update until the app state is `started`. On create it does not wait for apps nothing deploys yet: `git_push` and `kamal` apps (and apps without a `deployment` block) run after their first push, and a `parent_image` app with `deploy_on_source_change = false` runs after its first deploy. On update it waits only when the update deploys the app or the app has been deployed before; for `git_push` and `kamal` apps it has no effect until the first push. Defaults to `false`.",
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
	for k, v := range appBlockAttributes() {
		s.Attributes[k] = v
	}
	for k, v := range appInlineAttributes() {
		s.Attributes[k] = v
	}
	return s
}

func (r *appResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appSchema()
}

func (r *appResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appSchema(), 0)
}

func (r *appResource) waitApp(ctx context.Context, timeout time.Duration, id string, done func(state string) bool) (*lyngbak.App, error) {
	var last *lyngbak.App
	err := waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		a, err := r.client.Apps.Get(ctx, id)
		if err != nil {
			return false, err
		}
		last = a
		if a.State == "failed" {
			return false, fmt.Errorf("app %s entered state %q", id, a.State)
		}
		return done(a.State), nil
	})
	return last, err
}

func appSettled(state string) bool {
	return state != "pending" && state != "cloning"
}

func appStarted(state string) bool {
	return state == "started" || state == "running"
}

func appTransient(state string) bool {
	switch state {
	case "deploying", "start_scheduled", "stop_scheduled", "restart_scheduled", "cloning":
		return true
	}
	return false
}

func (r *appResource) readApp(ctx context.Context, id string, m *appModel, imported bool) (bool, diag.Diagnostics) {
	got, err := r.client.Apps.Get(ctx, id)
	if lyngbak.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, diagFromError("Unable to read app", err)
	}
	if imported {
		seedImportedBlocks(got, m)
	}
	diags := appFromAPI(ctx, got, m)
	diags.Append(readAppInline(ctx, r.client, got, m, imported)...)
	return false, diags
}

func (r *appResource) setRunning(ctx context.Context, timeout time.Duration, id string, running bool) diag.Diagnostics {
	var diags diag.Diagnostics
	app, err := r.client.Apps.Get(ctx, id)
	if err != nil {
		return diagFromError("Unable to read app", err)
	}
	if appRunning(app.State) == running {
		return nil
	}
	action := lyngbak.AppStateScheduleStart
	if !running {
		action = lyngbak.AppStateScheduleStop
		if appTransient(app.State) {
			app, err = r.waitApp(ctx, timeout, id, func(s string) bool { return !appTransient(s) })
			if err != nil {
				diags.AddError("App did not leave a transitional state", err.Error())
				return diags
			}
			if !appRunning(app.State) {
				return nil
			}
		}
	}
	if _, err := r.client.Apps.UpdateState(ctx, id, action); err != nil {
		return diagFromError("Unable to change app state", err)
	}
	after, err := r.client.Apps.Get(ctx, id)
	if err != nil {
		return diagFromError("Unable to read app", err)
	}
	if appRunning(after.State) != running {
		detail := fmt.Sprintf("The API accepted %s but the app is still in state %q.", action, after.State)
		if running {
			detail += " The compute resource may be unpaid, inactive, or lack free RAM or disk for this app."
		}
		diags.AddError("App state did not change", detail)
	}
	return diags
}

func (r *appResource) converge(ctx context.Context, timeout time.Duration, id string, plan, current, prior appModel) diag.Diagnostics {
	var diags diag.Diagnostics
	if upd := appUpdateRequest(plan, current); *upd != (lyngbak.UpdateAppRequest{}) {
		if _, err := r.client.Apps.Update(ctx, id, upd); err != nil {
			diags.Append(diagFromError("Unable to update app", err)...)
			return diags
		}
	}
	for _, step := range appUpdateSteps {
		diags.Append(step(ctx, r.client, id, plan, prior)...)
		if diags.HasError() {
			return diags
		}
	}
	creating := prior.ID.IsNull()
	deployed := false
	switch {
	case !creating:
		var d diag.Diagnostics
		deployed, d = r.updateDeployment(ctx, timeout, id, plan, prior)
		diags.Append(d...)
	case deployOnCreate(plan):
		deployed = true
		diags.Append(r.deployApp(ctx, timeout, id)...)
	}
	if diags.HasError() {
		return diags
	}
	if plan.Running.IsNull() || plan.Running.IsUnknown() {
		return diags
	}
	diags.Append(r.setRunning(ctx, timeout, id, plan.Running.ValueBool())...)
	if diags.HasError() {
		return diags
	}
	if !plan.Running.ValueBool() || !plan.WaitForRunning.ValueBool() {
		return diags
	}
	wait := deployed || creating && runsAfterCreate(plan)
	if !creating && !deployed {
		app, err := r.client.Apps.Get(ctx, id)
		if err != nil {
			diags.Append(diagFromError("Unable to read app", err)...)
			return diags
		}
		wait = app.State != "assigned"
	}
	if !wait {
		return diags
	}
	if _, err := r.waitApp(ctx, timeout, id, appStarted); err != nil {
		diags.AddError("App did not start", err.Error())
	}
	return diags
}

func (r *appResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appModel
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
	body, diags := appCreateRequest(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.client.Apps.Create(ctx, body)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create app", err)...)
		return
	}
	saved := plan
	resp.Diagnostics.Append(appFromAPI(ctx, created, &saved)...)
	nullUnknownInlineIDs(&saved)
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() {
		return
	}
	settled, err := r.waitApp(ctx, timeout, created.UUID, appSettled)
	if err != nil {
		resp.Diagnostics.AddError("App did not finish provisioning", err.Error())
		return
	}
	resp.Diagnostics.Append(r.dropInjectedSSHKeys(ctx, created.UUID, plan, settled)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var current appModel
	resp.Diagnostics.Append(appFromAPI(ctx, settled, &current)...)
	resp.Diagnostics.Append(r.converge(ctx, timeout, created.UUID, plan, current, appModel{})...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, diags := r.readApp(ctx, created.UUID, &plan, false)
	resp.Diagnostics.Append(diags...)
	if gone {
		resp.Diagnostics.AddError("App disappeared", fmt.Sprintf("app %s was not found after create", created.UUID))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	imported, diags := takeImported(ctx, resp)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, diags := r.readApp(ctx, state.ID.ValueString(), &state, imported)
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

func (r *appResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appModel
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
	resp.Diagnostics.Append(r.converge(ctx, timeout, id, plan, state, state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	gone, diags := r.readApp(ctx, id, &plan, false)
	resp.Diagnostics.Append(diags...)
	if gone {
		resp.Diagnostics.AddError("App disappeared", fmt.Sprintf("app %s was not found after update", id))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appModel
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
	if err := r.client.Apps.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete app", err)...)
		return
	}
	err := waitGone(ctx, timeout, func(ctx context.Context) error {
		_, err := r.client.Apps.Get(ctx, id)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("App was not deleted", err.Error())
	}
}
