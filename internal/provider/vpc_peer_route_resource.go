package provider

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &vpcPeerRouteResource{}
	_ resource.ResourceWithImportState = &vpcPeerRouteResource{}
	_ resource.ResourceWithMoveState   = &vpcPeerRouteResource{}
	_ resource.ResourceWithModifyPlan  = &vpcPeerRouteResource{}
)

type vpcPeerRouteResource struct {
	base
}

func newVPCPeerRouteResource(providerType string) resource.Resource {
	return &vpcPeerRouteResource{base{providerType: providerType, suffix: "_vpc_peer_route"}}
}

type vpcPeerRouteModel struct {
	ID          types.String   `tfsdk:"id"`
	VPCID       types.String   `tfsdk:"vpc_id"`
	CIDR        types.String   `tfsdk:"cidr"`
	GatewayKind types.String   `tfsdk:"gateway_kind"`
	Description types.String   `tfsdk:"description"`
	Status      types.String   `tfsdk:"status"`
	Timeouts    timeouts.Value `tfsdk:"timeouts"`
}

func vpcPeerRouteSchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	return schema.Schema{
		MarkdownDescription: "Routes an IPv4 range that lives behind a VPN gateway into a Miget VPC. " +
			"Only `cloudflare` and `tailscale` gateways normally need a route: the ranges of `wireguard` and `ipsec` gateways are derived by the platform. " +
			"The API stages a route first (`pending`) and sends it to the cluster only when the VPC's staged routes are applied, which restarts every workload attached to the VPC. " +
			"This resource applies the VPC's staged routes right after creating the route and waits for it to become `applied`. Applying restarts the VPC's attached workloads. Routes created in parallel may be batched into fewer restarts, while `depends_on` between routes forces one apply and one restart per route; the number of restarts is not deterministic. " +
			"A route naming a gateway that is not running is not installed by the platform: create the gateway first by referencing its `vpc_id`. " +
			"Deleting an applied route withdraws it from the cluster, which restarts the attached workloads again. " +
			"Destroying or replacing a gateway, for example when its credentials change, sends the applied routes of its kind back to `pending`; the next plan shows an in-place update of `status`, and applying it applies the staged routes again, which restarts the attached workloads.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `vpc_id/route_id`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"vpc_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "VPC UUID. Changing it replaces the route.",
				PlanModifiers:       replace,
			},
			"cidr": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "IPv4 range on the far side of the gateway, for example `192.168.10.0/24`. Unique within the VPC. Changing it replaces the route.",
				Validators:          []validator.String{ipv4CIDR()},
				PlanModifiers:       replace,
			},
			"gateway_kind": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Kind of gateway the range sits behind: `wireguard`, `cloudflare`, `ipsec`, `tailscale` or `egress`. Changing it replaces the route.",
				Validators:          []validator.String{stringvalidator.OneOf("wireguard", "cloudflare", "ipsec", "tailscale", "egress")},
				PlanModifiers:       replace,
			},
			"description": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Free-text note, for example what lives in the range. Defaults to an empty string. Changing or removing it replaces the route.",
				Default:             stringdefault.StaticString(""),
				PlanModifiers:       replace,
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Route status: `pending` (staged), `applied` or `failed`. A `pending` route plans an update to `applied`, which applies the VPC's staged routes.",
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *vpcPeerRouteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = vpcPeerRouteSchema()
}

func (r *vpcPeerRouteResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, vpcPeerRouteSchema(), 0)
}

func (r *vpcPeerRouteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vpc_id"), parts[0])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (r *vpcPeerRouteResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var status types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("status"), &status)...)
	if status.ValueString() == "pending" {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("status"), "applied")...)
	}
}

func (m *vpcPeerRouteModel) fill(vpcID string, in *lyngbak.VPCPeerRoute) {
	m.ID = types.StringValue(vpcID + "/" + in.UUID)
	m.VPCID = types.StringValue(vpcID)
	m.CIDR = types.StringValue(in.CIDR)
	m.GatewayKind = types.StringValue(in.GatewayKind)
	m.Description = types.StringValue("")
	if in.Description != nil {
		m.Description = types.StringValue(*in.Description)
	}
	m.Status = types.StringValue(in.Status)
}

func (r *vpcPeerRouteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpcPeerRouteModel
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
	created, err := r.client.VPN.CreatePeerRoute(ctx, vpcID, &lyngbak.CreateVPCPeerRouteRequest{
		CIDR:        plan.CIDR.ValueString(),
		GatewayKind: plan.GatewayKind.ValueString(),
		Description: plan.Description.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create VPC peer route", err)...)
		return
	}
	plan.fill(vpcID, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	final, diags := r.applyAndWait(ctx, timeout, vpcID, created.UUID)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.fill(vpcID, final)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcPeerRouteResource) applyAndWait(ctx context.Context, timeout time.Duration, vpcID, routeID string) (*lyngbak.VPCPeerRoute, diag.Diagnostics) {
	if _, err := r.client.VPN.ApplyPeerRoutes(ctx, vpcID); err != nil && !isNothingStaged(err) {
		return nil, diagFromError("Unable to apply VPC peer routes", err)
	}
	var final *lyngbak.VPCPeerRoute
	err := waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		got, err := r.client.VPN.GetPeerRoute(ctx, vpcID, routeID)
		if err != nil {
			return false, err
		}
		switch got.Status {
		case "applied":
			final = got
			return true, nil
		case "failed":
			return false, fmt.Errorf("VPC peer route %s entered status \"failed\": the platform reported a failure and the API gives no reason", routeID)
		}
		return false, nil
	})
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("VPC peer route was not applied", err.Error())
		return nil, diags
	}
	return final, nil
}

func (r *vpcPeerRouteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpcPeerRouteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VPC peer route", err.Error())
		return
	}
	got, err := r.client.VPN.GetPeerRoute(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPC peer route", err)...)
		return
	}
	state.fill(parts[0], got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpcPeerRouteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state vpcPeerRouteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update VPC peer route", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var got *lyngbak.VPCPeerRoute
	if state.Status.ValueString() == "pending" {
		got, diags = r.applyAndWait(ctx, timeout, parts[0], parts[1])
		resp.Diagnostics.Append(diags...)
	} else if got, err = r.client.VPN.GetPeerRoute(ctx, parts[0], parts[1]); err != nil {
		resp.Diagnostics.Append(diagFromUpdateError("Unable to read VPC peer route", err)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	plan.fill(parts[0], got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcPeerRouteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpcPeerRouteModel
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
		resp.Diagnostics.AddError("Unable to delete VPC peer route", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.client.VPN.DeletePeerRoute(ctx, parts[0], parts[1]); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete VPC peer route", err)...)
		return
	}
	err = waitVPCObjectGone(ctx, timeout, "VPC peer route "+parts[1], func(ctx context.Context) (string, error) {
		got, err := r.client.VPN.GetPeerRoute(ctx, parts[0], parts[1])
		if err != nil {
			return "", err
		}
		return got.Status, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPC peer route was not deleted", err.Error())
	}
}

func isNothingStaged(err error) bool {
	var apiErr *lyngbak.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnprocessableEntity && strings.Contains(apiErr.Error(), "no pending routes")
}

type ipv4CIDRValidator struct{}

func ipv4CIDR() validator.String { return ipv4CIDRValidator{} }

func (ipv4CIDRValidator) Description(context.Context) string {
	return "value must be an IPv4 range such as 192.168.10.0/24"
}

func (v ipv4CIDRValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v ipv4CIDRValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	ip, _, err := net.ParseCIDR(req.ConfigValue.ValueString())
	if err != nil || ip.To4() == nil || strings.Contains(req.ConfigValue.ValueString(), ":") {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid IPv4 range", fmt.Sprintf("%q: %s.", req.ConfigValue.ValueString(), v.Description(ctx)))
	}
}
