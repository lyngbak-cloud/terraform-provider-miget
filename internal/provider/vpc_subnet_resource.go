package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &vpcSubnetResource{}
	_ resource.ResourceWithImportState = &vpcSubnetResource{}
	_ resource.ResourceWithMoveState   = &vpcSubnetResource{}
)

type vpcSubnetResource struct {
	base
}

func newVPCSubnetResource(providerType string) resource.Resource {
	return &vpcSubnetResource{base{providerType: providerType, suffix: "_vpc_subnet"}}
}

type vpcSubnetModel struct {
	ID        types.String   `tfsdk:"id"`
	VPCID     types.String   `tfsdk:"vpc_id"`
	Name      types.String   `tfsdk:"name"`
	Family    types.String   `tfsdk:"family"`
	CIDRV4    types.String   `tfsdk:"cidr_v4"`
	CIDRV6    types.String   `tfsdk:"cidr_v6"`
	Public    types.Bool     `tfsdk:"public"`
	Status    types.String   `tfsdk:"status"`
	GatewayV4 types.String   `tfsdk:"gateway_v4"`
	GatewayV6 types.String   `tfsdk:"gateway_v6"`
	Timeouts  timeouts.Value `tfsdk:"timeouts"`
}

func vpcSubnetSchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	return schema.Schema{
		MarkdownDescription: "Manages a subnet of a Miget VPC. Subnets cannot be changed in place: changing any argument replaces the subnet. A subnet with workloads attached cannot be deleted.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `vpc_id/subnet_id`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"vpc_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "VPC UUID. Changing it replaces the subnet.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Subnet name, unique within the VPC: 2-30 lowercase letters, digits and hyphens. Changing it replaces the subnet.",
				PlanModifiers:       replace,
			},
			"family": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("dual"),
				MarkdownDescription: "Address families: `dual`, `ipv4` or `ipv6`. Defaults to `dual`. Changing it replaces the subnet.",
				Validators:          []validator.String{stringvalidator.OneOf("dual", "ipv4", "ipv6")},
				PlanModifiers:       replace,
			},
			"cidr_v4": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "IPv4 range inside the VPC's range, not overlapping another subnet, for example `10.224.16.0/24`. Required unless `family` is `ipv6`, where it must be omitted. Changing it replaces the subnet.",
				Validators:          []validator.String{canonicalCIDR(false)},
				PlanModifiers:       replace,
			},
			"cidr_v6": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "IPv6 range. Derived from the VPC's range when omitted; required when `family` is `ipv6`, and must be omitted when it is `ipv4`. Changing it replaces the subnet.",
				Validators:          []validator.String{canonicalCIDR(true)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"public": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "Public subnets keep the platform's default route; private ones send egress through the VPC's own gateway. Defaults to `true`. Changing it replaces the subnet.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Subnet status: `pending`, `active`, `failed` or `deleting`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"gateway_v4": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "IPv4 gateway address of the subnet.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"gateway_v6": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "IPv6 gateway address of the subnet.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Delete: true}),
		},
	}
}

func (r *vpcSubnetResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = vpcSubnetSchema()
}

func (r *vpcSubnetResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, vpcSubnetSchema(), 0)
}

func (r *vpcSubnetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vpc_id"), parts[0])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (m *vpcSubnetModel) fill(vpcID string, s *lyngbak.VPCSubnet) {
	m.ID = types.StringValue(vpcID + "/" + s.UUID)
	m.VPCID = types.StringValue(vpcID)
	m.Name = types.StringValue(s.Name)
	m.Family = types.StringValue(s.Family)
	m.CIDRV4 = types.StringPointerValue(s.CIDRV4)
	m.CIDRV6 = types.StringPointerValue(s.CIDRV6)
	m.Public = types.BoolValue(s.Public)
	m.Status = types.StringValue(s.Status)
	m.GatewayV4 = types.StringPointerValue(s.GatewayV4)
	m.GatewayV6 = types.StringPointerValue(s.GatewayV6)
}

func (r *vpcSubnetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpcSubnetModel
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
	in := &lyngbak.CreateVPCSubnetRequest{
		Name:   plan.Name.ValueString(),
		Family: plan.Family.ValueString(),
		CIDRV4: plan.CIDRV4.ValueString(),
		Public: lyngbak.Ptr(plan.Public.ValueBool()),
	}
	if knownString(plan.CIDRV6) {
		in.CIDRV6 = plan.CIDRV6.ValueString()
	}
	created, err := r.client.VPCs.CreateSubnet(ctx, vpcID, in)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create VPC subnet", err)...)
		return
	}
	plan.fill(vpcID, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var final *lyngbak.VPCSubnet
	err = waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		s, err := r.client.VPCs.GetSubnet(ctx, vpcID, created.UUID)
		if err != nil {
			return false, err
		}
		switch s.Status {
		case "active":
			final = s
			return true, nil
		case "failed", "deleting":
			return false, fmt.Errorf("subnet %s entered status %q", created.UUID, s.Status)
		}
		return false, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPC subnet did not become active", err.Error())
		return
	}
	plan.fill(vpcID, final)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcSubnetResource) ids(id string) (string, string, error) {
	parts, err := splitID(id, 2)
	if err != nil {
		return "", "", err
	}
	return parts[0], parts[1], nil
}

func (r *vpcSubnetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpcSubnetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	vpcID, subnetID, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VPC subnet", err.Error())
		return
	}
	got, err := r.client.VPCs.GetSubnet(ctx, vpcID, subnetID)
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPC subnet", err)...)
		return
	}
	state.fill(vpcID, got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpcSubnetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan vpcSubnetModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcSubnetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpcSubnetModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	vpcID, subnetID, err := r.ids(state.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete VPC subnet", err.Error())
		return
	}
	if err := r.client.VPCs.DeleteSubnet(ctx, vpcID, subnetID); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete VPC subnet", err)...)
		return
	}
	err = waitVPCObjectGone(ctx, timeout, "subnet "+subnetID, func(ctx context.Context) (string, error) {
		s, err := r.client.VPCs.GetSubnet(ctx, vpcID, subnetID)
		if err != nil {
			return "", err
		}
		return s.Status, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPC subnet was not deleted", err.Error())
	}
}
