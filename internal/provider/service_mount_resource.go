package provider

import (
	"context"
	"fmt"
	"regexp"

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
	_ resource.ResourceWithConfigure   = &serviceMountResource{}
	_ resource.ResourceWithImportState = &serviceMountResource{}
	_ resource.ResourceWithMoveState   = &serviceMountResource{}
)

type serviceMountResource struct {
	base
}

func newServiceMountResource(providerType string) resource.Resource {
	return &serviceMountResource{base{providerType: providerType, suffix: "_service_mount"}}
}

type serviceMountModel struct {
	ID         types.String `tfsdk:"id"`
	ServiceID  types.String `tfsdk:"service_id"`
	AppID      types.String `tfsdk:"app_id"`
	MountPoint types.String `tfsdk:"mount_point"`
	Label      types.String `tfsdk:"label"`
	SubPath    types.String `tfsdk:"sub_path"`
}

func serviceMountSchema() schema.Schema {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	return schema.Schema{
		MarkdownDescription: "Mounts a shared storage service into a Miget app. An app mounts a given service at most once.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `service_id/app_id`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"service_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the shared storage service. Changing it replaces the mount.",
				PlanModifiers:       replace,
			},
			"app_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "App UUID. Changing it replaces the mount.",
				PlanModifiers:       replace,
			},
			"mount_point": replaceComputedString("Container mount path, for example `/data`. Defaults to the service's `mount_point`. Changing it replaces the mount."),
			"label":       replaceComputedString("Label of the storage add-on the mount creates on the app. Defaults to a label chosen by the API. Changing it replaces the mount."),
			"sub_path": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Subdirectory of the shared volume to mount instead of its root, as a relative path such as `media/uploads`; created when missing. Changing it replaces the mount.",
				Validators:          []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`), "must be a relative path of segments made of letters, digits, '.', '_' and '-'")},
				PlanModifiers:       replace,
			},
		},
	}
}

func (r *serviceMountResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = serviceMountSchema()
}

func (r *serviceMountResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, serviceMountSchema(), 0)
}

func (r *serviceMountResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts, err := splitID(req.ID, 2)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("service_id"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("app_id"), parts[1])...)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func findMount(s *lyngbak.Service, appID string) *lyngbak.ServiceMount {
	for i := range s.Mounts {
		if s.Mounts[i].AppID == appID {
			return &s.Mounts[i]
		}
	}
	return nil
}

func (m *serviceMountModel) fill(mt *lyngbak.ServiceMount) {
	m.MountPoint = types.StringValue(mt.MountPoint)
	m.Label = stringOrNull(mt.Label)
	m.SubPath = stringOrNull(mt.SubPath)
}

func (r *serviceMountResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serviceMountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	serviceID, appID := plan.ServiceID.ValueString(), plan.AppID.ValueString()
	svc, err := r.client.Services.MountApp(ctx, serviceID, &lyngbak.MountAppRequest{
		AppID:      appID,
		MountPoint: plan.MountPoint.ValueString(),
		Label:      plan.Label.ValueString(),
		SubPath:    plan.SubPath.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to mount service", err)...)
		return
	}
	mt := findMount(svc, appID)
	if mt == nil {
		resp.Diagnostics.AddError("Unable to mount service", fmt.Sprintf("service %s does not list a mount for app %s", serviceID, appID))
		return
	}
	plan.ID = types.StringValue(serviceID + "/" + appID)
	plan.fill(mt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serviceMountResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serviceMountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read service mount", err.Error())
		return
	}
	svc, err := r.client.Services.Get(ctx, parts[0])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read service mount", err)...)
		return
	}
	mt := findMount(svc, parts[1])
	if mt == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	state.ServiceID = types.StringValue(parts[0])
	state.AppID = types.StringValue(parts[1])
	state.fill(mt)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *serviceMountResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan serviceMountModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serviceMountResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serviceMountModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Services.UnmountApp(ctx, state.ServiceID.ValueString(), state.AppID.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to unmount service", err)...)
	}
}
