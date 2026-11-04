package provider

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &vpcAttachmentResource{}
	_ resource.ResourceWithImportState = &vpcAttachmentResource{}
	_ resource.ResourceWithMoveState   = &vpcAttachmentResource{}

	_ resource.ResourceWithValidateConfig = &vpcAttachmentResource{}
)

type vpcAttachmentResource struct {
	base
}

func newVPCAttachmentResource(providerType string) resource.Resource {
	return &vpcAttachmentResource{base{providerType: providerType, suffix: "_vpc_attachment"}}
}

type vpcAttachmentModel struct {
	ID             types.String   `tfsdk:"id"`
	VPCID          types.String   `tfsdk:"vpc_id"`
	SubnetID       types.String   `tfsdk:"subnet_id"`
	AttachableType types.String   `tfsdk:"attachable_type"`
	AttachableID   types.String   `tfsdk:"attachable_id"`
	StaticIP       types.Bool     `tfsdk:"static_ip"`
	Status         types.String   `tfsdk:"status"`
	FQDN           types.String   `tfsdk:"fqdn"`
	AddressV4      types.String   `tfsdk:"address_v4"`
	AddressV6      types.String   `tfsdk:"address_v6"`
	WorkloadName   types.String   `tfsdk:"workload_name"`
	Timeouts       timeouts.Value `tfsdk:"timeouts"`
}

func vpcAttachmentSchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	return schema.Schema{
		MarkdownDescription: "Attaches an app, add-on or service to a subnet of a Miget VPC, giving the workload an interface and a name inside the VPC. " +
			"Attaching and detaching both restart the workload; for a database that is a database restart. " +
			"The workload must run on a resource in the VPC's region and can be attached to one VPC only. Detaching an app that was never deployed has been observed to fail, leaving the attachment in `failed` with no reason from the API: deploy the app first, or `terraform state rm` the attachment and delete the app. " +
			"The app resource has no VPC attributes: a workload's VPC membership is owned by this resource alone. " +
			"Attachments cannot be changed in place: changing any argument detaches and re-attaches the workload.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `vpc_id/attachment_id`.",
				PlanModifiers:       keep,
			},
			"vpc_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "VPC UUID. Changing it replaces the attachment.",
				PlanModifiers:       replace,
			},
			"subnet_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the subnet of the VPC to join. Changing it replaces the attachment.",
				PlanModifiers:       replace,
			},
			"attachable_type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Kind of workload: `App`, `Addon` or `Service`. Only `postgres`, `valkey`, `mysql` and cronjob add-ons can be attached; storage add-ons cannot, and add-ons that belong to a service are attached through the service. Changing it replaces the attachment.",
				Validators:          []validator.String{stringvalidator.OneOf("App", "Addon", "Service")},
				PlanModifiers:       replace,
			},
			"attachable_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the workload: the app, the add-on or the service. For an add-on pass the add-on resource's `uuid` attribute, not its `id`. Changing it replaces the attachment.",
				PlanModifiers:       replace,
			},
			"static_ip": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(false),
				MarkdownDescription: "Give the workload a fixed address on the subnet instead of a dynamic one. Apps only, and the app must run a single replica without auto-scaling. The address is allocated when the workload is attached and is known after the first apply. Only the app's web workload gets the address; it is deployed with the `Recreate` strategy, so every deploy has a brief downtime, and workers and cron jobs keep dynamic addresses. Defaults to `false`. Changing it replaces the attachment.",
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Attachment status: `pending`, `active`, `failed` or `detaching`.",
				PlanModifiers:       keep,
			},
			"fqdn": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Name the workload answers to inside the VPC. For a static attachment the name resolves to the fixed address (`address_v4`, and `address_v6` when the subnet has IPv6). Empty for cronjob add-ons.",
				PlanModifiers:       keep,
			},
			"address_v4": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Fixed IPv4 address of the workload inside the VPC when `static_ip` is `true`; null otherwise.",
				PlanModifiers:       keep,
			},
			"address_v6": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Fixed IPv6 address of the workload inside the VPC when `static_ip` is `true` and the subnet has an IPv6 range; null otherwise.",
				PlanModifiers:       keep,
			},
			"workload_name": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Name of the attached workload.",
				PlanModifiers:       keep,
			},
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Delete: true}),
		},
	}
}

func (r *vpcAttachmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = vpcAttachmentSchema()
}

func (r *vpcAttachmentResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, vpcAttachmentSchema(), 0)
}

func (r *vpcAttachmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("vpc_id"), parts[0])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (m *vpcAttachmentModel) fill(vpcID string, a *lyngbak.VPCAttachment) {
	m.ID = types.StringValue(vpcID + "/" + a.UUID)
	m.VPCID = types.StringValue(vpcID)
	m.SubnetID = types.StringPointerValue(a.SubnetUUID)
	m.AttachableType = types.StringValue(a.AttachableType)
	m.AttachableID = types.StringPointerValue(a.AttachableUUID)
	m.StaticIP = types.BoolValue(a.StaticIP)
	m.Status = types.StringValue(a.Status)
	m.FQDN = types.StringPointerValue(a.FQDN)
	m.AddressV4 = types.StringPointerValue(a.AddressV4)
	m.AddressV6 = types.StringPointerValue(a.AddressV6)
	m.WorkloadName = types.StringValue(a.WorkloadName)
}

func (r *vpcAttachmentResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var typ, id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("attachable_type"), &typ)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("attachable_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if knownString(typ) && typ.ValueString() == "Addon" && knownString(id) && strings.Contains(id.ValueString(), "/") {
		resp.Diagnostics.AddAttributeError(path.Root("attachable_id"), "Invalid add-on identifier", "`attachable_id` for an add-on must be the bare add-on UUID, for example `"+r.providerType+"_app_addon.<name>.uuid`, not the `app_id/addon_uuid` resource id.")
	}
}

func (r *vpcAttachmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan vpcAttachmentModel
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
	in := &lyngbak.CreateVPCAttachmentRequest{
		SubnetUUID:     plan.SubnetID.ValueString(),
		AttachableType: plan.AttachableType.ValueString(),
		AttachableUUID: plan.AttachableID.ValueString(),
	}
	if plan.StaticIP.ValueBool() {
		in.StaticIP = lyngbak.Ptr(true)
	}
	created, err := r.client.VPCs.CreateAttachment(ctx, vpcID, in)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create VPC attachment", err)...)
		return
	}
	plan.fill(vpcID, created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var final *lyngbak.VPCAttachment
	err = waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		a, err := r.client.VPCs.GetAttachment(ctx, vpcID, created.UUID)
		if err != nil {
			return false, err
		}
		switch a.Status {
		case "active":
			final = a
			return true, nil
		case "failed":
			return false, fmt.Errorf("attachment %s entered status \"failed\": the daemon reported a failure and the API gives no reason; check that the workload is deployed and running in the VPC's region", created.UUID)
		case "detaching":
			return false, fmt.Errorf("attachment %s entered status \"detaching\"", created.UUID)
		}
		return false, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPC attachment did not become active", err.Error())
		return
	}
	plan.fill(vpcID, final)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcAttachmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state vpcAttachmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read VPC attachment", err.Error())
		return
	}
	got, err := r.client.VPCs.GetAttachment(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read VPC attachment", err)...)
		return
	}
	state.fill(parts[0], got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *vpcAttachmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan vpcAttachmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *vpcAttachmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state vpcAttachmentModel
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
		resp.Diagnostics.AddError("Unable to delete VPC attachment", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := r.client.VPCs.DeleteAttachment(ctx, parts[0], parts[1]); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete VPC attachment", err)...)
		return
	}
	err = waitVPCAttachmentGone(ctx, timeout, parts[1], func(ctx context.Context) (string, error) {
		a, err := r.client.VPCs.GetAttachment(ctx, parts[0], parts[1])
		if err != nil {
			return "", err
		}
		return a.Status, nil
	})
	if err != nil {
		resp.Diagnostics.AddError("VPC attachment was not deleted", err.Error())
	}
}

func waitVPCAttachmentGone(ctx context.Context, timeout time.Duration, id string, status func(context.Context) (string, error)) error {
	return waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		s, err := status(ctx)
		if lyngbak.IsNotFound(err) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if s == "failed" {
			return false, fmt.Errorf("detaching attachment %s failed: the daemon reported a failure and the API gives no reason; deploy the workload and retry, or run `terraform state rm` on the attachment and delete the workload", id)
		}
		return false, nil
	})
}
