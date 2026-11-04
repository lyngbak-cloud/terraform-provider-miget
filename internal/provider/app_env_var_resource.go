package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &appEnvVarResource{}
	_ resource.ResourceWithImportState = &appEnvVarResource{}
	_ resource.ResourceWithMoveState   = &appEnvVarResource{}
)

type appEnvVarResource struct {
	base
}

func newAppEnvVarResource(providerType string) resource.Resource {
	return &appEnvVarResource{base{providerType: providerType, suffix: "_app_env_var"}}
}

type appEnvVarModel struct {
	ID    types.String `tfsdk:"id"`
	AppID types.String `tfsdk:"app_id"`
	Key   types.String `tfsdk:"key"`
	Value types.String `tfsdk:"value"`
}

func appEnvVarSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages one environment variable of a Miget app. Add-on connection variables are managed by the platform and cannot be managed here. Do not combine with the inline `env` attribute on the app for the same app.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `app_id/key`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"app_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "App UUID. Changing it replaces the variable.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"key": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Variable name. Changing it replaces the variable.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"value": schema.StringAttribute{
				Required:            true,
				Sensitive:           true,
				MarkdownDescription: "Variable value. Changing it updates the variable in place.",
			},
		},
	}
}

func (r *appEnvVarResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appEnvVarSchema()
}

func (r *appEnvVarResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appEnvVarSchema(), 0)
}

func (r *appEnvVarResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAppChild(ctx, req, resp, "key")
}

func (r *appEnvVarResource) refuseAddonKey(ctx context.Context, app, key string) diag.Diagnostics {
	got, err := r.client.Apps.Get(ctx, app)
	if err != nil {
		return diagFromError("Unable to read app", err)
	}
	declared, _ := addonVarSources(got.Addons)
	_, excluded, diags := appVarsAPI(r.client, app, got).userVars(ctx)
	if !diags.HasError() && (declared[key] || excluded[key]) {
		diags.AddAttributeError(path.Root("key"), "Add-on connection variable",
			fmt.Sprintf("%s is set by an add-on and managed by the platform; it cannot be managed as a variable.", key))
	}
	return diags
}

func (r *appEnvVarResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appEnvVarModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, key := plan.AppID.ValueString(), plan.Key.ValueString()
	resp.Diagnostics.Append(r.refuseAddonKey(ctx, app, key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Vars.Create(ctx, app, key, plan.Value.ValueString()); err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create app variable", err)...)
		return
	}
	plan.ID = types.StringValue(app + "/" + key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appEnvVarResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appEnvVarModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vars, err := r.client.Vars.List(ctx, state.AppID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read app variables", err)...)
		return
	}
	for _, v := range vars {
		if v.Key == state.Key.ValueString() {
			state.Value = types.StringValue(v.Value)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *appEnvVarResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan appEnvVarModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, key := plan.AppID.ValueString(), plan.Key.ValueString()
	resp.Diagnostics.Append(r.refuseAddonKey(ctx, app, key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Vars.Update(ctx, app, &lyngbak.UpdateAppVarRequest{Key: key, Value: plan.Value.ValueString()}); err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update app variable", err)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appEnvVarResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appEnvVarModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Vars.Delete(ctx, state.AppID.ValueString(), state.Key.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete app variable", err)...)
	}
}

func importAppChild(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, childAttr string) {
	importParentChild(ctx, req, resp, "app_id", childAttr)
}

func importParentChild(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, parentAttr, childAttr string) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(parentAttr), parts[0])...)
	if childAttr != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(childAttr), parts[1])...)
	}
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}
