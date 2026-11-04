package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &appCronjobResource{}
	_ resource.ResourceWithImportState = &appCronjobResource{}
	_ resource.ResourceWithMoveState   = &appCronjobResource{}
)

type appCronjobResource struct {
	base
}

func newAppCronjobResource(providerType string) resource.Resource {
	return &appCronjobResource{base{providerType: providerType, suffix: "_app_cronjob"}}
}

type appCronjobModel struct {
	ID       types.String `tfsdk:"id"`
	AppID    types.String `tfsdk:"app_id"`
	Label    types.String `tfsdk:"label"`
	Command  types.String `tfsdk:"command"`
	Schedule types.String `tfsdk:"schedule"`
	Status   types.String `tfsdk:"status"`
}

func appCronjobSchema() schema.Schema {
	nonEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	return schema.Schema{
		MarkdownDescription: "Manages a cron job of a Miget app. Do not combine with the inline `cronjobs` attribute on the app for the same app.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Identifier in the form `app_id/cronjob_uuid`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"app_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "App UUID. Changing it replaces the cron job.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"label": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Cron job label. Changing it updates the job in place.",
				Validators:          nonEmpty,
			},
			"command": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Command to run. Changing it updates the job in place.",
				Validators:          nonEmpty,
			},
			"schedule": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Cron expression, for example `*/30 * * * *`. Changing it replaces the job.",
				Validators:          nonEmpty,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"status": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Job status: `running` or `stopped`.",
			},
		},
	}
}

func (r *appCronjobResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appCronjobSchema()
}

func (r *appCronjobResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appCronjobSchema(), 0)
}

func (r *appCronjobResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAppChild(ctx, req, resp, "")
}

func (m *appCronjobModel) fill(j *lyngbak.Cronjob) {
	m.Label = types.StringValue(j.Label)
	m.Command = types.StringValue(j.Command)
	m.Schedule = types.StringValue(j.CronExpression)
	m.Status = types.StringValue(j.Status)
}

func (r *appCronjobResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appCronjobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	app := plan.AppID.ValueString()
	created, err := r.client.Cronjobs.Create(ctx, app, &lyngbak.CreateAppCronjobRequest{
		Label:        plan.Label.ValueString(),
		ScheduleType: "cron",
		Cron:         plan.Schedule.ValueString(),
		Command:      plan.Command.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create app cron job", err)...)
		return
	}
	plan.ID = types.StringValue(app + "/" + created.UUID)
	plan.fill(created)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appCronjobResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appCronjobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read app cron job", err.Error())
		return
	}
	got, err := r.client.Cronjobs.Get(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read app cron job", err)...)
		return
	}
	state.AppID = types.StringValue(parts[0])
	state.fill(got)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *appCronjobResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appCronjobModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update app cron job", err.Error())
		return
	}
	updated, err := r.client.Cronjobs.Update(ctx, parts[0], parts[1], &lyngbak.UpdateAppCronjobRequest{
		Label:   plan.Label.ValueString(),
		Command: plan.Command.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to update app cron job", err)...)
		return
	}
	plan.ID = state.ID
	plan.fill(updated)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *appCronjobResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appCronjobModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to delete app cron job", err.Error())
		return
	}
	if err := r.client.Cronjobs.Delete(ctx, parts[0], parts[1]); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete app cron job", err)...)
	}
}
