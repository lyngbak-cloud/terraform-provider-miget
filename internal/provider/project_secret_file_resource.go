package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &projectSecretFileResource{}
	_ resource.ResourceWithImportState = &projectSecretFileResource{}
	_ resource.ResourceWithMoveState   = &projectSecretFileResource{}
)

type projectSecretFileResource struct {
	base
}

func newProjectSecretFileResource(providerType string) resource.Resource {
	return &projectSecretFileResource{base{providerType: providerType, suffix: "_project_secret_file"}}
}

type projectSecretFileModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Filename  types.String `tfsdk:"filename"`
	Text      types.String `tfsdk:"text"`
	Name      types.String `tfsdk:"name"`
}

func projectSecretFileSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a secret file mounted into the apps of a Miget project. The file text is never returned by the API and is kept from configuration. Import with `project_id/name` or `project_id/filename`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `project_id/name`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"project_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Project UUID. Changing it replaces the secret file.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"filename": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Path of the file inside the app. Changing it replaces the secret file.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"text": schema.StringAttribute{
				Required:            true,
				Sensitive:           true,
				MarkdownDescription: "File contents. Write-only: the API never returns it, so it is not imported and drift is not detected. Changing it updates the file in place.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier assigned by the API.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *projectSecretFileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = projectSecretFileSchema()
}

func (r *projectSecretFileResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, projectSecretFileSchema(), 0)
}

func (r *projectSecretFileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importSecretFile(ctx, req, resp, "project_id", func(ctx context.Context, parent string) ([]lyngbak.SecretFile, error) {
		return r.client.ProjectSecretFiles.List(ctx, parent)
	})
}

func (r *projectSecretFileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan projectSecretFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	project := plan.ProjectID.ValueString()
	created, err := r.client.ProjectSecretFiles.Create(ctx, project, &lyngbak.SecretFileRequest{
		Filename: plan.Filename.ValueString(),
		Text:     plan.Text.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create project secret file", err)...)
		return
	}
	plan.Name = types.StringValue(created.Name)
	plan.ID = types.StringValue(project + "/" + created.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectSecretFileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state projectSecretFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.ProjectSecretFiles.Get(ctx, state.ProjectID.ValueString(), state.Name.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read project secret file", err)...)
		return
	}
	state.Filename = types.StringValue(got.Filename)
	state.Name = types.StringValue(got.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *projectSecretFileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state projectSecretFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.ProjectSecretFiles.Update(ctx, state.ProjectID.ValueString(), state.Name.ValueString(), &lyngbak.SecretFileRequest{
		Text: plan.Text.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update project secret file", err)...)
		return
	}
	plan.ID = state.ID
	plan.Name = state.Name
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *projectSecretFileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state projectSecretFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.ProjectSecretFiles.Delete(ctx, state.ProjectID.ValueString(), state.Name.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete project secret file", err)...)
	}
}
