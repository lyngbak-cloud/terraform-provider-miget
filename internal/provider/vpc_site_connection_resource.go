package provider

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &siteConnectionResource{}
	_ resource.ResourceWithImportState = &siteConnectionResource{}
	_ resource.ResourceWithMoveState   = &siteConnectionResource{}
)

type siteConnectionResource struct {
	base
}

func newSiteConnectionResource(providerType string) resource.Resource {
	return &siteConnectionResource{base{providerType: providerType, suffix: "_vpc_site_connection"}}
}

type siteConnectionModel struct {
	ID          types.String   `tfsdk:"id"`
	VPCID       types.String   `tfsdk:"vpc_id"`
	Name        types.String   `tfsdk:"name"`
	RemoteCIDRs types.List     `tfsdk:"remote_cidrs"`
	Tunnels     types.List     `tfsdk:"tunnels"`
	PeerASN     types.Int64    `tfsdk:"peer_asn"`
	Status      types.String   `tfsdk:"status"`
	PublicIP    types.String   `tfsdk:"public_ip"`
	PeerKind    types.String   `tfsdk:"peer_kind"`
	Timeouts    timeouts.Value `tfsdk:"timeouts"`
}

var siteConnectionTunnelType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"remote_gateway": types.StringType,
	"psk":            types.StringType,
}}

func replaceOnTunnelCount() planmodifier.List {
	const desc = "Replaces the connection when the number of tunnels changes."
	return listplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.ListRequest, resp *listplanmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = !req.StateValue.IsNull() && !req.PlanValue.IsUnknown() && len(req.StateValue.Elements()) != len(req.PlanValue.Elements())
	}, desc, desc)
}

func siteConnectionSchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		MarkdownDescription: "Creates a site-to-site IPsec connection between a Miget VPC and a network that runs elsewhere (AWS today). " +
			"The platform creates the VPC's IPsec gateway with the first connection and takes one public IPv4 address from the region's pool for it; each connection is billed for as long as it exists. " +
			"The gateway is not a Terraform resource. Its address belongs to the gateway: deleting the last connection stops the billing, but the address stays held until the VPC is deleted, and this provider cannot release it separately. Set `vpc_id` from `lyngbak_vpc.<name>.id` so Terraform destroys the connections before the VPC. " +
			"Observed on the dev API: further connections on the same VPC reuse the gateway's address, so all connections of a VPC report the same `public_ip`. " +
			"Only the first tunnel of a connection is used today; additional tunnels are stored but inactive. " +
			"Read `public_ip` and enter it as the customer gateway address on the far side. " +
			"The connection is ready when the platform has created and configured it (`active`); that does not mean the tunnel is up, because the API reports no tunnel state, and a remote gateway that is unreachable does not keep the connection `pending`. " +
			"Connections cannot be changed in place: changing any argument deletes the connection and creates a new one.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `vpc_id/connection_id`.",
				PlanModifiers:       keep,
			},
			"vpc_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "VPC UUID. Changing it replaces the connection.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Connection name, unique within the VPC: 2-30 lowercase letters, digits and hyphens, starting and ending with a letter or digit. Changing it replaces the connection.",
				Validators: []validator.String{
					stringvalidator.LengthBetween(2, 30),
					stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`), "must contain only lowercase letters, digits and hyphens, and start and end with a letter or digit"),
				},
				PlanModifiers: replace,
			},
			"remote_cidrs": schema.ListAttribute{
				Required:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "IPv4 ranges of the far side, for example `[\"10.0.0.0/16\"]`. Traffic to anything outside them is not routed over the tunnel. Changing it replaces the connection.",
				Validators:          []validator.List{listvalidator.SizeAtLeast(1), listvalidator.ValueStringsAre(ipv4CIDR())},
				PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
			"tunnels": schema.ListNestedAttribute{
				Required:            true,
				MarkdownDescription: "Tunnels from the far side's configuration, in order. AWS provides two; the platform uses only the first today. Changing a `remote_gateway`, or the number of tunnels, replaces the connection.",
				Validators:          []validator.List{listvalidator.SizeAtLeast(1)},
				PlanModifiers:       []planmodifier.List{replaceOnTunnelCount()},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"remote_gateway": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "Public address of the far side's tunnel endpoint.",
							Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
							PlanModifiers:       replace,
						},
						"psk": schema.StringAttribute{
							Required:            true,
							Sensitive:           true,
							MarkdownDescription: "Pre-shared key of the tunnel. The API stores it encrypted and never returns it." + writeOnlyNote,
							Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
							PlanModifiers:       []planmodifier.String{writeOnlyReplaceString()},
						},
					},
				},
			},
			"peer_asn": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "BGP ASN of the far side, when it runs BGP. Changing it replaces the connection.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Connection status: `pending`, `active`, `failed` or `deleting`. `active` means the platform configured the connection, not that the tunnel is established.",
			},
			"public_ip": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Public IPv4 address of the connection. Enter it as the customer gateway address on the far side.",
				PlanModifiers:       keep,
			},
			"peer_kind": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Kind of the far side; `aws` is the only one the API supports.",
				PlanModifiers:       keep,
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Delete: true}),
		},
	}
}

func (r *siteConnectionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = siteConnectionSchema()
}

func (r *siteConnectionResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, siteConnectionSchema(), 0)
}

func (r *siteConnectionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vpc_id"), parts[0])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (m *siteConnectionModel) fill(ctx context.Context, vpcID string, in *lyngbak.SiteConnection) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(vpcID + "/" + in.UUID)
	m.VPCID = types.StringValue(vpcID)
	m.Name = types.StringValue(in.Name)
	m.PeerKind = types.StringValue(in.PeerKind)
	m.Status = types.StringValue(in.Status)
	m.PublicIP = types.StringPointerValue(in.PublicIP)
	if in.PeerASN != nil {
		m.PeerASN = types.Int64Value(int64(*in.PeerASN))
	} else {
		m.PeerASN = types.Int64Null()
	}
	m.RemoteCIDRs, diags = types.ListValueFrom(ctx, types.StringType, in.RemoteCIDRs)

	psks := map[int]attr.Value{}
	for i, v := range m.Tunnels.Elements() {
		if obj, ok := v.(types.Object); ok {
			psks[i] = obj.Attributes()["psk"]
		}
	}
	tunnels := make([]attr.Value, len(in.RemoteGateways))
	for i, gw := range in.RemoteGateways {
		psk, ok := psks[i].(types.String)
		if !ok {
			psk = types.StringNull()
		}
		obj, d := types.ObjectValue(siteConnectionTunnelType.AttrTypes, map[string]attr.Value{
			"remote_gateway": types.StringValue(gw),
			"psk":            psk,
		})
		diags.Append(d...)
		tunnels[i] = obj
	}
	list, d := types.ListValue(siteConnectionTunnelType, tunnels)
	diags.Append(d...)
	m.Tunnels = list
	return diags
}

func (m *siteConnectionModel) tunnelRequests(ctx context.Context) ([]lyngbak.SiteConnectionTunnel, diag.Diagnostics) {
	var in []struct {
		RemoteGateway types.String `tfsdk:"remote_gateway"`
		PSK           types.String `tfsdk:"psk"`
	}
	diags := m.Tunnels.ElementsAs(ctx, &in, false)
	out := make([]lyngbak.SiteConnectionTunnel, len(in))
	for i, t := range in {
		out[i] = lyngbak.SiteConnectionTunnel{RemoteGateway: t.RemoteGateway.ValueString(), PSK: t.PSK.ValueString()}
	}
	return out, diags
}

func (r *siteConnectionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteConnectionModel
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
	var cidrs []string
	resp.Diagnostics.Append(plan.RemoteCIDRs.ElementsAs(ctx, &cidrs, false)...)
	tunnels, d := plan.tunnelRequests(ctx)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := &lyngbak.CreateVPCSiteConnectionRequest{Name: plan.Name.ValueString(), RemoteCIDRs: cidrs, Tunnels: tunnels}
	if !plan.PeerASN.IsNull() {
		asn := int(plan.PeerASN.ValueInt64())
		body.PeerASN = &asn
	}
	vpcID := plan.VPCID.ValueString()
	created, err := r.client.VPN.CreateSiteConnection(ctx, vpcID, body)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create VPC site connection", err)...)
		return
	}
	resp.Diagnostics.Append(plan.fill(ctx, vpcID, created)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var final *lyngbak.SiteConnection
	err = waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		got, err := r.client.VPN.GetSiteConnection(ctx, vpcID, created.UUID)
		if err != nil {
			return false, err
		}
		switch got.Status {
		case "active":
			final = got
			return true, nil
		case "failed":
			return false, fmt.Errorf("VPC site connection %s entered status \"failed\": the platform reported a failure and the API gives no reason; the failed connection is replaced on the next apply", created.UUID)
		case "deleting":
			return false, fmt.Errorf("VPC site connection %s entered status \"deleting\"", created.UUID)
		}
		return false, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPC site connection did not become active", err.Error())
		return
	}
	resp.Diagnostics.Append(plan.fill(ctx, vpcID, final)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteConnectionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteConnectionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VPC site connection", err.Error())
		return
	}
	got, err := r.client.VPN.GetSiteConnection(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPC site connection", err)...)
		return
	}
	resp.Diagnostics.Append(state.fill(ctx, parts[0], got)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteConnectionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan siteConnectionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteConnectionResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state siteConnectionModel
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
		resp.Diagnostics.AddError("Unable to delete VPC site connection", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.client.VPN.DeleteSiteConnection(ctx, parts[0], parts[1]); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete VPC site connection", err)...)
		return
	}
	err = waitVPCObjectGone(ctx, timeout, "VPC site connection "+parts[1], func(ctx context.Context) (string, error) {
		got, err := r.client.VPN.GetSiteConnection(ctx, parts[0], parts[1])
		if err != nil {
			return "", err
		}
		return got.Status, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPC site connection was not deleted", err.Error())
	}
}
