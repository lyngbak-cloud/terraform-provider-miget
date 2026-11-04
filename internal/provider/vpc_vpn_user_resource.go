package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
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
	_ resource.ResourceWithConfigure   = &vpnUserResource{}
	_ resource.ResourceWithImportState = &vpnUserResource{}
	_ resource.ResourceWithMoveState   = &vpnUserResource{}
)

type vpnUserResource struct {
	base
}

func newVPNUserResource(providerType string) resource.Resource {
	return &vpnUserResource{base{providerType: providerType, suffix: "_vpc_vpn_user"}}
}

type vpnUserModel struct {
	ID             types.String   `tfsdk:"id"`
	VPCID          types.String   `tfsdk:"vpc_id"`
	Name           types.String   `tfsdk:"name"`
	Status         types.String   `tfsdk:"status"`
	AllocatedV4    types.String   `tfsdk:"allocated_v4"`
	PublicKey      types.String   `tfsdk:"public_key"`
	Config         types.String   `tfsdk:"config"`
	ConfigFilename types.String   `tfsdk:"config_filename"`
	Timeouts       timeouts.Value `tfsdk:"timeouts"`
}

func vpnUserSchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		MarkdownDescription: "Registers a device (a WireGuard peer) on the WireGuard gateway of a Miget VPC. " +
			"The VPC must have a `wireguard` VPN gateway: set `vpc_id` from the gateway's `vpc_id` so the device is created after it. " +
			"Replacing or disabling the gateway deletes its devices on the server, so add `lifecycle { replace_triggered_by = [<gateway>.id] }` to recreate them with the gateway. " +
			"The device's WireGuard configuration can be downloaded from the API exactly once, so it is read when the device is created and kept in `config`; it is empty after import. " +
			"Devices cannot be changed in place: changing any argument revokes the device and registers a new one with a new configuration.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `vpc_id/user_id`.",
				PlanModifiers:       keep,
			},
			"vpc_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "VPC UUID. Changing it replaces the device.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Device name, unique within the gateway: 2-30 lowercase letters, digits and hyphens, starting and ending with a letter or digit. Changing it replaces the device.",
				Validators: []validator.String{
					stringvalidator.LengthBetween(2, 30),
					stringvalidator.RegexMatches(regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$`), "must contain only lowercase letters, digits and hyphens, and start and end with a letter or digit"),
				},
				PlanModifiers: replace,
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Device status: `pending`, `active` or `failed`.",
				PlanModifiers:       keep,
			},
			"allocated_v4": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "IPv4 address the device answers to inside the VPC.",
				PlanModifiers:       keep,
			},
			"public_key": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "WireGuard public key of the device.",
				PlanModifiers:       keep,
			},
			"config": schema.StringAttribute{
				Computed:            true,
				Sensitive:           true,
				MarkdownDescription: "WireGuard client configuration for the device, including its private key, ready for `wg-quick` or the WireGuard app. Read once at creation; empty after import.",
				PlanModifiers:       keep,
			},
			"config_filename": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Suggested file name for `config`. Empty after import.",
				PlanModifiers:       keep,
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Delete: true}),
		},
	}
}

func (r *vpnUserResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = vpnUserSchema()
}

func (r *vpnUserResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, vpnUserSchema(), 0)
}

func (r *vpnUserResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vpc_id"), parts[0])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (m *vpnUserModel) fill(vpcID string, u *lyngbak.VPNUser) {
	m.ID = types.StringValue(vpcID + "/" + u.UUID)
	m.VPCID = types.StringValue(vpcID)
	m.Name = types.StringValue(u.Name)
	m.Status = types.StringValue(u.Status)
	m.AllocatedV4 = types.StringPointerValue(u.AllocatedV4)
	m.PublicKey = types.StringPointerValue(u.PublicKey)
}

func (r *vpnUserResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpnUserModel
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
	created, err := r.client.VPN.CreateUser(ctx, vpcID, &lyngbak.CreateVPNUserRequest{Name: plan.Name.ValueString()})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create VPN user", err)...)
		return
	}
	plan.fill(vpcID, created)
	plan.Config = types.StringNull()
	plan.ConfigFilename = types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var final *lyngbak.VPNUser
	err = waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		u, err := r.client.VPN.GetUser(ctx, vpcID, created.UUID)
		if err != nil {
			return false, err
		}
		switch u.Status {
		case "active":
			final = u
			return true, nil
		case "failed":
			return false, fmt.Errorf("VPN user %s entered status \"failed\": the platform reported a failure and the API gives no reason; check that the VPC's WireGuard gateway is active", created.UUID)
		}
		return false, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPN user did not become active", err.Error())
		return
	}
	plan.fill(vpcID, final)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	unavailable := fmt.Sprintf("The configuration of VPN user %s is no longer available: the API hands it out once, within 15 minutes of creation. The device is replaced on the next apply, or delete it and create it again.", created.UUID)
	if !final.ConfigAvailable {
		resp.Diagnostics.AddError("VPN user configuration unavailable", unavailable)
		return
	}
	cfg, err := readVPNUserConfig(ctx, r.client.VPN, vpcID, created.UUID)
	switch {
	case errors.Is(err, errVPNUserConfigGone):
		resp.Diagnostics.AddError("VPN user configuration unavailable", unavailable)
		return
	case err != nil && ctx.Err() != nil:
		resp.Diagnostics.AddError("VPN user configuration unavailable", fmt.Sprintf("Timed out waiting for the VPN user config of %s: %v. The device is replaced on the next apply.", created.UUID, err))
		return
	case err != nil:
		resp.Diagnostics.AddError("VPN user configuration unavailable", unavailable+" API error: "+err.Error())
		return
	}
	plan.Config = types.StringValue(cfg.Config)
	plan.ConfigFilename = types.StringValue(cfg.Filename)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

var errVPNUserConfigGone = errors.New("VPN user configuration is no longer available")

func readVPNUserConfig(ctx context.Context, vpn *lyngbak.VPNService, vpcID, id string) (*lyngbak.VPNUserConfig, error) {
	timeout := 20 * time.Minute
	if deadline, ok := ctx.Deadline(); ok {
		timeout = time.Until(deadline)
	}
	var out *lyngbak.VPNUserConfig
	err := waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		cfg, err := vpn.GetUserConfig(ctx, vpcID, id)
		if err == nil {
			out = cfg
			return true, nil
		}
		var apiErr *lyngbak.APIError
		if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusGone {
			return false, err
		}
		u, err := vpn.GetUser(ctx, vpcID, id)
		if err != nil {
			return false, err
		}
		if !u.ConfigAvailable {
			return false, errVPNUserConfigGone
		}
		return false, nil
	})
	return out, err
}

func (r *vpnUserResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpnUserModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VPN user", err.Error())
		return
	}
	got, err := r.client.VPN.GetUser(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPN user", err)...)
		return
	}
	state.fill(parts[0], got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpnUserResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan vpnUserModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpnUserResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpnUserModel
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
		resp.Diagnostics.AddError("Unable to delete VPN user", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	before, err := r.client.VPN.GetUser(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to delete VPN user", err)...)
		return
	}
	if err := r.client.VPN.DeleteUser(ctx, parts[0], parts[1]); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete VPN user", err)...)
		return
	}
	stillFailed := false
	err = waitVPCObjectGone(ctx, timeout, "VPN user "+parts[1], func(ctx context.Context) (string, error) {
		u, err := r.client.VPN.GetUser(ctx, parts[0], parts[1])
		if err != nil {
			return "", err
		}
		stillFailed = before.Status == "failed" && u.Status == "failed"
		if stillFailed {
			return "deleting", nil
		}
		return u.Status, nil
	})
	if err != nil && stillFailed {
		resp.Diagnostics.AddError("VPN user was not deleted", fmt.Sprintf("VPN user %s was already in status \"failed\" before deletion; the revoke was requested, but the platform has not removed it yet (%v). Run destroy again later, or `terraform state rm` the user if it never goes away.", parts[1], err))
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("VPN user was not deleted", err.Error())
	}
}
