package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &containerRegistryCredentialResource{}
	_ resource.ResourceWithImportState = &containerRegistryCredentialResource{}
	_ resource.ResourceWithMoveState   = &containerRegistryCredentialResource{}
)

type containerRegistryCredentialResource struct {
	base
}

func newContainerRegistryCredentialResource(providerType string) resource.Resource {
	return &containerRegistryCredentialResource{base{providerType: providerType, suffix: "_container_registry_credential"}}
}

type containerRegistryCredentialModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	Registry         types.String `tfsdk:"registry"`
	Username         types.String `tfsdk:"username"`
	Token            types.String `tfsdk:"token"`
	RegistryHostname types.String `tfsdk:"registry_hostname"`
	SkipValidation   types.Bool   `tfsdk:"skip_validation"`
}

func containerRegistryCredentialSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages credentials for pulling images from a private container registry.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Credential UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Credential name.",
			},
			"registry": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Registry type: one of `docker_hub`, `github`, `gitlab`, `aws_ecr`, `azure`, `digitalocean`, `quay`, `generic`.",
				Validators: []validator.String{stringvalidator.OneOf(
					"docker_hub", "github", "gitlab", "aws_ecr", "azure", "digitalocean", "quay", "generic",
				)},
			},
			"username": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Registry user name.",
			},
			"token": schema.StringAttribute{
				Required:            true,
				Sensitive:           true,
				MarkdownDescription: "Registry password or access token. Write-only: the API never returns it, so it is not imported and drift is not detected. Changing it rotates the stored secret.",
			},
			"registry_hostname": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Registry hostname. Required for `generic`, `aws_ecr` and `azure`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"skip_validation": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: "Skip live credential validation (non-production environments only). Write-only: not returned by the API and not imported.",
			},
		},
	}
}

func (r *containerRegistryCredentialResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = containerRegistryCredentialSchema()
}

func (r *containerRegistryCredentialResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, containerRegistryCredentialSchema(), 0)
}

func registryCredentialUpdateRequest(plan, state containerRegistryCredentialModel) *lyngbak.UpdateContainerRegistryCredentialRequest {
	req := &lyngbak.UpdateContainerRegistryCredentialRequest{
		Name:             plan.Name.ValueString(),
		Registry:         plan.Registry.ValueString(),
		Username:         plan.Username.ValueString(),
		RegistryHostname: plan.RegistryHostname.ValueString(),
		SkipValidation:   lyngbak.Ptr(plan.SkipValidation.ValueBool()),
	}
	if !plan.Token.Equal(state.Token) {
		req.Token = plan.Token.ValueString()
	}
	return req
}

func registryCredentialFromAPI(m *containerRegistryCredentialModel, c *lyngbak.ContainerRegistryCredential) {
	m.ID = types.StringValue(c.UUID)
	m.Name = types.StringValue(c.Name)
	m.Registry = types.StringValue(c.Registry)
	m.Username = types.StringValue(c.Username)
	m.RegistryHostname = types.StringValue(c.RegistryHostname)
}

func (r *containerRegistryCredentialResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan containerRegistryCredentialModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.client.RegistryCredentials.Create(ctx, &lyngbak.CreateContainerRegistryCredentialRequest{
		Name:             plan.Name.ValueString(),
		Registry:         plan.Registry.ValueString(),
		Username:         plan.Username.ValueString(),
		Token:            plan.Token.ValueString(),
		RegistryHostname: plan.RegistryHostname.ValueString(),
		SkipValidation:   lyngbak.Ptr(plan.SkipValidation.ValueBool()),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create container registry credential", err)...)
		return
	}
	registryCredentialFromAPI(&plan, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *containerRegistryCredentialResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state containerRegistryCredentialModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.RegistryCredentials.Get(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read container registry credential", err)...)
		return
	}
	registryCredentialFromAPI(&state, got)
	if state.SkipValidation.IsNull() {
		state.SkipValidation = types.BoolValue(false)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *containerRegistryCredentialResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state containerRegistryCredentialModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	updated, err := r.client.RegistryCredentials.Update(ctx, state.ID.ValueString(), registryCredentialUpdateRequest(plan, state))
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update container registry credential", err)...)
		return
	}
	registryCredentialFromAPI(&plan, updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *containerRegistryCredentialResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state containerRegistryCredentialModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.RegistryCredentials.Delete(ctx, state.ID.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete container registry credential", err)...)
	}
}
