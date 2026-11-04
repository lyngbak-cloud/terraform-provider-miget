package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &projectResource{}
	_ resource.ResourceWithImportState = &projectResource{}
	_ resource.ResourceWithMoveState   = &projectResource{}
)

var projectDeleteWait = 60 * time.Second

type projectResource struct {
	base
}

func newProjectResource(providerType string) resource.Resource {
	return &projectResource{base{providerType: providerType, suffix: "_project"}}
}

type projectModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
}

type projectResourceModel struct {
	projectModel
	Env types.Map `tfsdk:"env"`
}

func projectSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a Miget project: a named group of apps and resources. Destroying the project deletes every app and service in it on the server, including ones Terraform does not manage. A project that still holds buckets cannot be deleted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Project UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Project name. Must be unique within the workspace.",
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(""),
				MarkdownDescription: "Project description. Defaults to an empty string.",
			},
			"env": envAttribute("_project_env_var"),
		},
	}
}

func (r *projectResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = projectSchema()
}

func (r *projectResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, projectSchema(), 0)
}

func projectFromAPI(m *projectModel, in *lyngbak.Project) {
	m.ID = types.StringValue(in.UUID)
	m.Name = types.StringValue(in.Name)
	m.Description = types.StringValue(in.Description)
}

func (r *projectResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.client.Projects.Create(ctx, &lyngbak.CreateProjectRequest{
		Name:        plan.Name.ValueString(),
		Description: plan.Description.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create project", err)...)
		return
	}
	projectFromAPI(&plan.projectModel, created)
	env := plan.Env
	plan.Env = types.MapNull(types.StringType)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.Env = env
	r.applyEnv(ctx, &plan, types.MapNull(types.StringType), &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) applyEnv(ctx context.Context, plan *projectResourceModel, prior types.Map, diags *diag.Diagnostics) {
	api := projectVarsAPI(r.client, plan.ID.ValueString())
	diags.Append(syncEnv(ctx, api, prior, plan.Env)...)
	if diags.HasError() {
		return
	}
	diags.Append(readEnv(ctx, api, &plan.Env, false)...)
}

func (r *projectResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	imported, diags := takeImported(ctx, resp)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.Projects.Get(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read project", err)...)
		return
	}
	projectFromAPI(&state.projectModel, got)
	resp.Diagnostics.Append(readEnv(ctx, projectVarsAPI(r.client, got.UUID), &state.Env, imported)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *projectResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.client.Projects.Update(ctx, state.ID.ValueString(), &lyngbak.UpdateProjectRequest{
		Name:        plan.Name.ValueString(),
		Description: lyngbak.Ptr(plan.Description.ValueString()),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update project", err)...)
		return
	}
	projectFromAPI(&plan.projectModel, updated)
	r.applyEnv(ctx, &plan, state.Env, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if err := r.client.Projects.Delete(ctx, id); err != nil {
		if !lyngbak.IsNotFound(err) {
			resp.Diagnostics.Append(diagFromError("Unable to delete project", err)...)
		}
		return
	}
	err := waitGone(ctx, projectDeleteWait, func(ctx context.Context) error {
		_, err := r.client.Projects.Get(ctx, id)
		return err
	})
	if err == nil {
		return
	}
	resp.Diagnostics.AddError("Project was not deleted", r.deleteFailure(ctx, id, err))
}

func (r *projectResource) deleteFailure(ctx context.Context, id string, cause error) string {
	buckets, err := r.client.Buckets.List(ctx)
	if err != nil {
		return cause.Error()
	}
	var held []string
	for _, b := range buckets {
		if b.ProjectID != nil && *b.ProjectID == id {
			held = append(held, fmt.Sprintf("%s (%s)", b.Label, b.UUID))
		}
	}
	if len(held) == 0 {
		return cause.Error()
	}
	return fmt.Sprintf("The project still has buckets assigned: %s. Delete them or move them to another project first.", strings.Join(held, ", "))
}
