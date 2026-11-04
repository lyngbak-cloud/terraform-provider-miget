package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure      = &appPortResource{}
	_ resource.ResourceWithImportState    = &appPortResource{}
	_ resource.ResourceWithMoveState      = &appPortResource{}
	_ resource.ResourceWithValidateConfig = &appPortResource{}
)

type appPortResource struct {
	base
}

func newAppPortResource(providerType string) resource.Resource {
	return &appPortResource{base{providerType: providerType, suffix: "_app_port"}}
}

type appPortModel struct {
	ID               types.String `tfsdk:"id"`
	AppID            types.String `tfsdk:"app_id"`
	InternalPort     types.Int64  `tfsdk:"internal_port"`
	Protocol         types.String `tfsdk:"protocol"`
	Public           types.Bool   `tfsdk:"public"`
	ExternalPort     types.Int64  `tfsdk:"external_port"`
	PublicEndpoint   types.String `tfsdk:"public_endpoint"`
	EndpointHostname types.String `tfsdk:"endpoint_hostname"`
}

func appPortSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Manages an additional TCP/UDP port of a Miget app. Port `5000` is the app's fixed HTTP port and cannot be managed. Do not combine with the inline `ports` attribute on the app for the same app.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `app_id/port_id`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"app_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "App UUID. Changing it replaces the port.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"internal_port": schema.Int64Attribute{
				Required:            true,
				MarkdownDescription: "Port the app listens on, 1-65535, except `5000`. Changing it replaces the port.",
				Validators:          []validator.Int64{int64validator.Between(1, 65535)},
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"protocol": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "`tcp` or `udp`. Changing it replaces the port.",
				Validators:          []validator.String{stringvalidator.OneOf("tcp", "udp")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"public": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: "Expose the port on a public endpoint. Defaults to `false`. Changing it updates the port in place.",
			},
			"external_port": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "Public port assigned by the platform while the port is exposed.",
			},
			"public_endpoint": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Public endpoint of the port while it is exposed.",
			},
			"endpoint_hostname": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Hostname of the public endpoint while the port is exposed.",
			},
		},
	}
}

func (r *appPortResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appPortSchema()
}

func (r *appPortResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appPortSchema(), 0)
}

func (r *appPortResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAppChild(ctx, req, resp, "")
}

func (r *appPortResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var port types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("internal_port"), &port)...)
	if !port.IsNull() && !port.IsUnknown() && port.ValueInt64() == fixedPort {
		resp.Diagnostics.AddAttributeError(path.Root("internal_port"), "Fixed port",
			"Port 5000 is the app's fixed HTTP port; it always exists and cannot be managed as a port resource.")
	}
}

func (m *appPortModel) fill(p *lyngbak.Port) {
	m.InternalPort = types.Int64Value(p.InternalPort)
	m.Protocol = types.StringValue(p.Protocol)
	m.Public = types.BoolValue(p.Public)
	m.ExternalPort = types.Int64PointerValue(p.ExternalPort)
	m.PublicEndpoint = types.StringValue(p.PublicEndpoint)
	m.EndpointHostname = types.StringValue(p.EndpointHostname)
}

func (r *appPortResource) ids(id string) (string, int64, error) {
	parts, err := splitID(id, 2)
	if err != nil {
		return "", 0, err
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	return parts[0], n, err
}

func (r *appPortResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appPortModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app := plan.AppID.ValueString()
	created, err := r.client.Ports.Create(ctx, app, &lyngbak.CreateAppPortRequest{
		InternalPort: plan.InternalPort.ValueInt64(),
		Protocol:     plan.Protocol.ValueString(),
		Public:       lyngbak.Ptr(plan.Public.ValueBool()),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create app port", err)...)
		return
	}
	plan.ID = types.StringValue(app + "/" + strconv.FormatInt(created.ID, 10))
	plan.fill(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appPortResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appPortModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, id, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to read app port", err.Error())
		return
	}
	got, err := r.client.Ports.Get(ctx, app, id)
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read app port", err)...)
		return
	}
	state.AppID = types.StringValue(app)
	state.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *appPortResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appPortModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, id, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to update app port", err.Error())
		return
	}
	var updated *lyngbak.Port
	if plan.Public.ValueBool() {
		updated, err = r.client.Ports.ExposePublicly(ctx, app, id)
	} else {
		updated, err = r.client.Ports.MakePrivate(ctx, app, id)
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update app port", err)...)
		return
	}
	plan.ID = state.ID
	plan.fill(updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appPortResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appPortModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app, id, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete app port", err.Error())
		return
	}
	if err := r.client.Ports.Delete(ctx, app, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete app port", err)...)
	}
}
