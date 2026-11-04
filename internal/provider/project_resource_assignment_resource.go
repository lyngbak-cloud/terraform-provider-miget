package provider

import (
	"context"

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
	_ resource.ResourceWithConfigure   = &projectResourceAssignmentResource{}
	_ resource.ResourceWithImportState = &projectResourceAssignmentResource{}
	_ resource.ResourceWithMoveState   = &projectResourceAssignmentResource{}
)

type projectResourceAssignmentResource struct {
	base
}

func newProjectResourceAssignmentResource(providerType string) resource.Resource {
	return &projectResourceAssignmentResource{base{providerType: providerType, suffix: "_project_resource_assignment"}}
}

type projectResourceAssignmentModel struct {
	ID                  types.String `tfsdk:"id"`
	ProjectID           types.String `tfsdk:"project_id"`
	ResourceID          types.String `tfsdk:"resource_id"`
	WithHostingProjects types.Bool   `tfsdk:"with_hosting_projects"`
}

func projectResourceAssignmentSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Assigns a Miget compute resource to a project. An assigned resource refuses apps and services from other projects, so apps and services that run on it should `depends_on` this assignment. Import sets `with_hosting_projects = false`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `project_id/resource_id`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Project UUID. Changing it replaces the assignment.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"resource_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Resource UUID. Changing it replaces the assignment.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"with_hosting_projects": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: "Also assign the resource to the projects hosting it. Defaults to `false`; import sets it to `false`. Changing it replaces the assignment.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *projectResourceAssignmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = projectResourceAssignmentSchema()
}

func (r *projectResourceAssignmentResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, projectResourceAssignmentSchema(), 0)
}

func (r *projectResourceAssignmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("resource_id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("with_hosting_projects"), false)...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (r *projectResourceAssignmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectResourceAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, res := plan.ProjectID.ValueString(), plan.ResourceID.ValueString()
	_, err := r.client.Projects.AssignResource(ctx, project, &lyngbak.AssignProjectResourceRequest{
		ResourceID:          res,
		WithHostingProjects: lyngbak.Ptr(plan.WithHostingProjects.ValueBool()),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to assign resource to project", err)...)
		return
	}
	plan.ID = types.StringValue(project + "/" + res)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResourceAssignmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectResourceAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project, err := r.client.Projects.Get(ctx, state.ProjectID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read project", err)...)
		return
	}
	for _, res := range project.Resources {
		if res.UUID == state.ResourceID.ValueString() {
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *projectResourceAssignmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan projectResourceAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResourceAssignmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectResourceAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.Projects.UnassignResource(ctx, state.ProjectID.ValueString(), state.ResourceID.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to unassign resource from project", err)...)
	}
}
