package provider

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure      = &vpnGatewayResource{}
	_ resource.ResourceWithImportState    = &vpnGatewayResource{}
	_ resource.ResourceWithMoveState      = &vpnGatewayResource{}
	_ resource.ResourceWithValidateConfig = &vpnGatewayResource{}
)

type vpnGatewayResource struct {
	base
}

func newVPNGatewayResource(providerType string) resource.Resource {
	return &vpnGatewayResource{base{providerType: providerType, suffix: "_vpc_vpn_gateway"}}
}

type vpnGatewayModel struct {
	ID           types.String   `tfsdk:"id"`
	VPCID        types.String   `tfsdk:"vpc_id"`
	Kind         types.String   `tfsdk:"kind"`
	Organization types.String   `tfsdk:"organization"`
	ClientID     types.String   `tfsdk:"client_id"`
	ClientSecret types.String   `tfsdk:"client_secret"`
	AuthKey      types.String   `tfsdk:"auth_key"`
	Status       types.String   `tfsdk:"status"`
	Endpoint     types.String   `tfsdk:"endpoint"`
	ExternalPort types.Int64    `tfsdk:"external_port"`
	PublicIP     types.String   `tfsdk:"public_ip"`
	Timeouts     timeouts.Value `tfsdk:"timeouts"`
}

var vpnGatewayKindFields = map[string][]string{
	"wireguard":  nil,
	"cloudflare": {"organization", "client_id", "client_secret"},
	"tailscale":  {"auth_key"},
}

func vpnGatewaySchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		MarkdownDescription: "Enables a VPN gateway on a Miget VPC. A VPC runs at most one gateway of each kind. " +
			"`wireguard` needs no settings: the platform allocates `endpoint` and `external_port`, and devices are added with the VPN user resource. " +
			"`cloudflare` (Cloudflare WARP) and `tailscale` terminate in your own Cloudflare Zero Trust or Tailscale account, need that account's credentials, and need peer routes before the networks behind them are reachable. " +
			"For these two kinds `active` means the platform started the connector, not that the account accepted the credentials: the API does not report enrollment, and a `cloudflare` gateway with invalid credentials has been observed to become `active`. Confirm the connector in the Cloudflare Zero Trust or Tailscale dashboard. " +
			"Each gateway is billed as a VPN add-on. Gateways cannot be changed in place: changing any argument replaces the gateway, and disabling a WireGuard gateway deletes every device registered against it. " +
			"`create_before_destroy` cannot be used: a VPC allows one gateway of each kind, so the replacement is refused while the old gateway exists.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `vpc_id/gateway_id`.",
				PlanModifiers:       keep,
			},
			"vpc_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "VPC UUID. Changing it replaces the gateway.",
				PlanModifiers:       replace,
			},
			"kind": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Gateway kind: `wireguard`, `cloudflare` or `tailscale`. Changing it replaces the gateway.",
				Validators:          []validator.String{stringvalidator.OneOf("wireguard", "cloudflare", "tailscale")},
				PlanModifiers:       replace,
			},
			"organization": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Cloudflare Zero Trust team name the gateway enrolls into. Required for `cloudflare`, not used by other kinds. Changing it replaces the gateway.",
				PlanModifiers:       replace,
			},
			"client_id": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "Cloudflare service token client ID. Required for `cloudflare`, not used by other kinds. The token must be allowed to enroll devices in the Zero Trust organization. Changing it replaces the gateway.",
				PlanModifiers:       replace,
			},
			"client_secret": writeOnlyString("Cloudflare service token client secret. Required for `cloudflare`, not used by other kinds.", true),
			"auth_key":      writeOnlyString("Tailscale auth key. Required for `tailscale`, not used by other kinds.", true),
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Gateway status: `pending`, `active`, `failed` or `disabling`.",
				PlanModifiers:       keep,
			},
			"endpoint": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Hostname WireGuard clients dial. Null for `cloudflare` and `tailscale`, which dial out.",
				PlanModifiers:       keep,
			},
			"external_port": schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "UDP port on `endpoint` for WireGuard. Null for other kinds.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"public_ip": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Public IPv4 address held exclusively by the gateway. Only site-to-site gateways take one, so it is null for every kind this resource manages.",
				PlanModifiers:       keep,
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Delete: true}),
		},
	}
}

func (r *vpnGatewayResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = vpnGatewaySchema()
}

func (r *vpnGatewayResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, vpnGatewaySchema(), 0)
}

func (r *vpnGatewayResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vpc_id"), parts[0])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (r *vpnGatewayResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	c := newDataStoreConfig(req.Config)
	kind, ok := c.str("kind")
	if !ok {
		return
	}
	need, ok := vpnGatewayKindFields[kind]
	if !ok {
		return
	}
	for _, n := range []string{"organization", "client_id", "client_secret", "auth_key"} {
		needed := slices.Contains(need, n)
		switch {
		case needed && !c.set(n):
			resp.Diagnostics.AddAttributeError(path.Root(n), "Missing attribute", fmt.Sprintf("`%s` is required for a %s gateway.", n, kind))
		case !needed && c.set(n):
			resp.Diagnostics.AddAttributeError(path.Root(n), "Unsupported attribute", fmt.Sprintf("`%s` is not used by a %s gateway.", n, kind))
		}
	}
}

func (m *vpnGatewayModel) fill(vpcID string, g *lyngbak.VPNGateway) {
	m.ID = types.StringValue(vpcID + "/" + g.UUID)
	m.VPCID = types.StringValue(vpcID)
	m.Kind = types.StringValue(g.Kind)
	m.Organization = types.StringPointerValue(g.Organization)
	m.ClientID = types.StringPointerValue(g.ClientID)
	m.Status = types.StringValue(g.Status)
	m.Endpoint = types.StringPointerValue(g.Endpoint)
	m.ExternalPort = types.Int64Null()
	if g.ExternalPort != nil {
		m.ExternalPort = types.Int64Value(int64(*g.ExternalPort))
	}
	m.PublicIP = types.StringPointerValue(g.PublicIP)
}

func vpnGatewayFailure(id, kind string) error {
	hint := ""
	switch kind {
	case "cloudflare":
		hint = " Check that `organization` is the Zero Trust team name and that the service token is allowed to enroll devices: a device enrollment rule with the Service Auth action must include it."
	case "tailscale":
		hint = " Check that `auth_key` is a valid, unexpired Tailscale auth key."
	}
	return fmt.Errorf("VPN gateway %s entered status \"failed\": the platform reported a failure and the API gives no reason.%s The failed gateway is replaced on the next apply.", id, hint)
}

func (r *vpnGatewayResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpnGatewayModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	vpcID := plan.VPCID.ValueString()
	created, err := r.client.VPN.CreateGateway(ctx, vpcID, &lyngbak.CreateVPNGatewayRequest{
		Kind:         plan.Kind.ValueString(),
		Organization: plan.Organization.ValueString(),
		ClientID:     plan.ClientID.ValueString(),
		ClientSecret: plan.ClientSecret.ValueString(),
		AuthKey:      plan.AuthKey.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create VPN gateway", err)...)
		return
	}
	plan.fill(vpcID, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var final *lyngbak.VPNGateway
	err = waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		g, err := r.client.VPN.GetGateway(ctx, vpcID, created.UUID)
		if err != nil {
			return false, err
		}
		switch g.Status {
		case "active":
			final = g
			return true, nil
		case "failed":
			return false, vpnGatewayFailure(created.UUID, g.Kind)
		case "disabling":
			return false, fmt.Errorf("VPN gateway %s entered status \"disabling\"", created.UUID)
		}
		return false, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPN gateway did not become active", err.Error())
		return
	}
	plan.fill(vpcID, final)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpnGatewayResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpnGatewayModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VPN gateway", err.Error())
		return
	}
	got, err := r.client.VPN.GetGateway(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPN gateway", err)...)
		return
	}
	state.fill(parts[0], got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpnGatewayResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan vpnGatewayModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpnGatewayResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpnGatewayModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete VPN gateway", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.client.VPN.DeleteGateway(ctx, parts[0], parts[1]); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete VPN gateway", err)...)
		return
	}
	err = waitVPCObjectGone(ctx, timeout, "VPN gateway "+parts[1], func(ctx context.Context) (string, error) {
		g, err := r.client.VPN.GetGateway(ctx, parts[0], parts[1])
		if err != nil {
			return "", err
		}
		return g.Status, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPN gateway was not deleted", err.Error())
	}
}
