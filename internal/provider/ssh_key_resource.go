package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &sshKeyResource{}
	_ resource.ResourceWithImportState = &sshKeyResource{}
	_ resource.ResourceWithMoveState   = &sshKeyResource{}
)

type sshKeyResource struct {
	base
}

func newSSHKeyResource(providerType string) resource.Resource {
	return &sshKeyResource{base{providerType: providerType, suffix: "_ssh_key"}}
}

type sshKeyModel struct {
	ID        types.String      `tfsdk:"id"`
	PublicKey sshPublicKeyValue `tfsdk:"public_key"`
}

func sshPublicKeyRequiresReplace() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = sshKeyFields(req.PlanValue.ValueString()) != sshKeyFields(req.StateValue.ValueString())
		},
		"Requires replacement when the key type or key data changes.",
		"Requires replacement when the key type or key data changes.",
	)
}

func sshKeySchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages an SSH public key of the authenticated user. Requires a personal API token, not a workspace-scoped one.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Numeric SSH key identifier.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"public_key": schema.StringAttribute{
				Required:            true,
				CustomType:          sshPublicKeyType{},
				MarkdownDescription: "Public key in OpenSSH format. Only the key type and key data are compared; the comment and surrounding whitespace are ignored. Changing the key replaces it.",
				PlanModifiers:       []planmodifier.String{sshPublicKeyRequiresReplace()},
			},
		},
	}
}

func (r *sshKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = sshKeySchema()
}

func (r *sshKeyResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, sshKeySchema(), 0)
}

func (r *sshKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if _, err := strconv.ParseInt(req.ID, 10, 64); err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "expected a numeric SSH key ID")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (r *sshKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.client.SSHKeys.Create(ctx, plan.PublicKey.ValueString())
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create SSH key", err)...)
		return
	}
	plan.ID = types.StringValue(strconv.FormatInt(created.ID, 10))
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := strconv.ParseInt(state.ID.ValueString(), 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid SSH key ID", "expected a numeric SSH key ID")
		return
	}
	got, err := r.client.SSHKeys.Get(ctx, id)
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read SSH key", err)...)
		return
	}
	state.PublicKey = newSSHPublicKeyValue(got.PublicKey)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *sshKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan sshKeyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sshKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sshKeyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id, err := strconv.ParseInt(state.ID.ValueString(), 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid SSH key ID", "expected a numeric SSH key ID")
		return
	}
	if err := r.client.SSHKeys.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete SSH key", err)...)
	}
}
