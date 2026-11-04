package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.ResourceWithConfigure        = &projectRestrictionResource{}
	_ resource.ResourceWithImportState      = &projectRestrictionResource{}
	_ resource.ResourceWithMoveState        = &projectRestrictionResource{}
	_ resource.ResourceWithConfigValidators = &projectRestrictionResource{}
)

type projectRestrictionResource struct {
	base
}

func newProjectRestrictionResource(providerType string) resource.Resource {
	return &projectRestrictionResource{base{providerType: providerType, suffix: "_project_restriction"}}
}

type projectRestrictionModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	UserEmail types.String `tfsdk:"user_email"`
	RoleName  types.String `tfsdk:"role_name"`
}

func projectRestrictionSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Grants one workspace member or workspace role access to a project. A project with no entries is open to the whole workspace; adding the first entry closes it to everyone not listed, and removing the last one reopens it. The workspace owner and holders of the built-in admin role always reach every project. Restricting projects is available on organization and enterprise workspaces only. Set exactly one of `user_email` and `role_name`. Import uses `project_id/restriction_id`, where the restriction ID is the numeric ID listed in the project's restrictions; an imported member entry has no `user_email` in state because the API identifies members by UUID only.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `project_id/restriction_id`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Project UUID. Changing it replaces the restriction.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user_email": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Email address of the workspace member to grant access to. The member must belong to the workspace and must not be its owner. Write-only: the API does not return it, so it is not imported and drift is not detected. Changing it replaces the restriction.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIf(replaceUnlessImported, "Replaces the restriction when the email changes.", "Replaces the restriction when the email changes.")},
			},
			"role_name": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Name of the workspace role to grant access to; everyone holding the role reaches the project. Changing it replaces the restriction.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
		},
	}
}

func replaceUnlessImported(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = !req.StateValue.IsNull() && !req.PlanValue.Equal(req.StateValue)
}

func (r *projectRestrictionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = projectRestrictionSchema()
}

func (r *projectRestrictionResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(path.MatchRoot("user_email"), path.MatchRoot("role_name")),
	}
}

func (r *projectRestrictionResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, projectRestrictionSchema(), 0)
}

func parseRestrictionID(id string) (string, int64, error) {
	parts, err := splitID(id, 2)
	if err != nil {
		return "", 0, err
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("restriction ID %q must be numeric", parts[1])
	}
	return parts[0], n, nil
}

func (r *projectRestrictionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	project, _, err := parseRestrictionID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Expected project_id/restriction_id: "+err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), project)...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (r *projectRestrictionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectRestrictionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project := plan.ProjectID.ValueString()
	created, err := r.client.Projects.CreateRestriction(ctx, project, &lyngbak.CreateProjectRestrictionRequest{
		UserEmail: plan.UserEmail.ValueString(),
		RoleName:  plan.RoleName.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create project restriction", err)...)
		return
	}
	plan.ID = types.StringValue(fmt.Sprintf("%s/%d", project, created.ID))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectRestrictionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectRestrictionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, id, err := parseRestrictionID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", err.Error())
		return
	}
	project, err := r.client.Projects.Get(ctx, projectID)
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read project", err)...)
		return
	}
	for _, entry := range project.Restrictions {
		if entry.ID != id {
			continue
		}
		state.ProjectID = types.StringValue(projectID)
		state.RoleName = types.StringPointerValue(entry.RoleName)
		if entry.RoleName != nil {
			state.UserEmail = types.StringNull()
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}
	resp.State.RemoveResource(ctx)
}

func (r *projectRestrictionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan projectRestrictionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectRestrictionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectRestrictionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	projectID, id, err := parseRestrictionID(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid ID", err.Error())
		return
	}
	if err := r.client.Projects.DeleteRestriction(ctx, projectID, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete project restriction", err)...)
	}
}
