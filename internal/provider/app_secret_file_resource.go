package provider

import (
	"context"
	"fmt"
	"strings"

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
	_ resource.ResourceWithConfigure   = &appSecretFileResource{}
	_ resource.ResourceWithImportState = &appSecretFileResource{}
	_ resource.ResourceWithMoveState   = &appSecretFileResource{}
)

type appSecretFileResource struct {
	base
}

func newAppSecretFileResource(providerType string) resource.Resource {
	return &appSecretFileResource{base{providerType: providerType, suffix: "_app_secret_file"}}
}

type appSecretFileModel struct {
	ID       types.String `tfsdk:"id"`
	AppID    types.String `tfsdk:"app_id"`
	Filename types.String `tfsdk:"filename"`
	Text     types.String `tfsdk:"text"`
	Name     types.String `tfsdk:"name"`
}

func appSecretFileSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages a secret file mounted into a Miget app. The file text is never returned by the API and is kept from configuration. Do not combine with the inline `secret_files` attribute on the app for the same app. Import with `app_id/name` or `app_id/filename`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `app_id/name`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"app_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "App UUID. Changing it replaces the secret file.",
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

func (r *appSecretFileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appSecretFileSchema()
}

func (r *appSecretFileResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appSecretFileSchema(), 0)
}

func (r *appSecretFileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importSecretFile(ctx, req, resp, "app_id", func(ctx context.Context, parent string) ([]lyngbak.SecretFile, error) {
		return r.client.SecretFiles.List(ctx, parent)
	})
}

func resolveSecretFileImport(ctx context.Context, id string, list func(context.Context, string) ([]lyngbak.SecretFile, error)) (string, string, error) {
	parent, ref, ok := strings.Cut(id, "/")
	if !ok || parent == "" || ref == "" {
		return "", "", fmt.Errorf("expected import ID in the form <parent_id>/<name or filename>, got %q", id)
	}
	files, err := list(ctx, parent)
	if err != nil {
		return "", "", err
	}
	for _, f := range files {
		if f.Name == ref {
			return parent, f.Name, nil
		}
	}
	for _, f := range files {
		if f.Filename == ref {
			return parent, f.Name, nil
		}
	}
	return "", "", fmt.Errorf("no secret file with name or filename %q under %s", ref, parent)
}

func importSecretFile(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, parentAttr string, list func(context.Context, string) ([]lyngbak.SecretFile, error)) {
	parent, name, err := resolveSecretFileImport(ctx, req.ID, list)
	if err != nil {
		resp.Diagnostics.AddError("Unable to import secret file", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parent+"/"+name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(parentAttr), parent)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (r *appSecretFileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appSecretFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app := plan.AppID.ValueString()
	created, err := r.client.SecretFiles.Create(ctx, app, &lyngbak.SecretFileRequest{
		Filename: plan.Filename.ValueString(),
		Text:     plan.Text.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create app secret file", err)...)
		return
	}
	plan.Name = types.StringValue(created.Name)
	plan.ID = types.StringValue(app + "/" + created.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appSecretFileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appSecretFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.SecretFiles.Get(ctx, state.AppID.ValueString(), state.Name.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read app secret file", err)...)
		return
	}
	state.Filename = types.StringValue(got.Filename)
	state.Name = types.StringValue(got.Name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *appSecretFileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appSecretFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	_, err := r.client.SecretFiles.Update(ctx, state.AppID.ValueString(), state.Name.ValueString(), &lyngbak.SecretFileRequest{
		Text: plan.Text.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update app secret file", err)...)
		return
	}
	plan.ID = state.ID
	plan.Name = state.Name
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appSecretFileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appSecretFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SecretFiles.Delete(ctx, state.AppID.ValueString(), state.Name.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete app secret file", err)...)
	}
}
