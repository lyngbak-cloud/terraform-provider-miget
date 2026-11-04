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
	_ resource.ResourceWithConfigure   = &projectEnvVarResource{}
	_ resource.ResourceWithImportState = &projectEnvVarResource{}
	_ resource.ResourceWithMoveState   = &projectEnvVarResource{}
)

type projectEnvVarResource struct {
	base
}

func newProjectEnvVarResource(providerType string) resource.Resource {
	return &projectEnvVarResource{base{providerType: providerType, suffix: "_project_env_var"}}
}

type projectEnvVarModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Key       types.String `tfsdk:"key"`
	Value     types.String `tfsdk:"value"`
}

func projectEnvVarSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages an environment variable shared by the apps of a Miget project. Service connection variables (`<NAME>_URL`) are managed by the platform and cannot be managed here. Do not combine with the inline `env` attribute on the project for the same project.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `project_id/key`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Project UUID. Changing it replaces the variable.",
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

func (r *projectEnvVarResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = projectEnvVarSchema()
}

func (r *projectEnvVarResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, projectEnvVarSchema(), 0)
}

func (r *projectEnvVarResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), parts[1])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (r *projectEnvVarResource) refuseServiceKey(ctx context.Context, project, key string) diag.Diagnostics {
	var diags diag.Diagnostics
	services, err := r.client.Services.List(ctx)
	if err != nil {
		return diagFromError("Unable to list services", err)
	}
	if serviceVarKeys(services, project)[key] {
		diags.AddAttributeError(path.Root("key"), "Service connection variable",
			fmt.Sprintf("%s is set by a service and managed by the platform; it cannot be managed as a variable.", key))
	}
	return diags
}

func (r *projectEnvVarResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectEnvVarModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, key := plan.ProjectID.ValueString(), plan.Key.ValueString()
	resp.Diagnostics.Append(r.refuseServiceKey(ctx, project, key)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.ProjectVars.Create(ctx, project, key, plan.Value.ValueString()); err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create project variable", err)...)
		return
	}
	plan.ID = types.StringValue(project + "/" + key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectEnvVarResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectEnvVarModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vars, err := r.client.ProjectVars.List(ctx, state.ProjectID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read project variables", err)...)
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

func (r *projectEnvVarResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan projectEnvVarModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.refuseServiceKey(ctx, plan.ProjectID.ValueString(), plan.Key.ValueString())...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.ProjectVars.Update(ctx, plan.ProjectID.ValueString(), plan.Key.ValueString(), plan.Value.ValueString()); err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update project variable", err)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectEnvVarResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectEnvVarModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.ProjectVars.Delete(ctx, state.ProjectID.ValueString(), state.Key.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete project variable", err)...)
	}
}
