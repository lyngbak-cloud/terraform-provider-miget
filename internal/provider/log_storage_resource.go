package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.ResourceWithConfigure      = &logStorageResource{}
	_ resource.ResourceWithImportState    = &logStorageResource{}
	_ resource.ResourceWithMoveState      = &logStorageResource{}
	_ resource.ResourceWithValidateConfig = &logStorageResource{}
)

type logStorageResource struct {
	base
}

func newLogStorageResource(providerType string) resource.Resource {
	return &logStorageResource{base{providerType: providerType, suffix: "_log_storage"}}
}

type logStorageModel struct {
	ID      types.String `tfsdk:"id"`
	Scope   types.String `tfsdk:"scope"`
	ScopeID types.String `tfsdk:"scope_id"`
	Value   types.String `tfsdk:"value"`
}

func logStorageSchema() schema.Schema {
	return schema.Schema{
		MarkdownDescription: "Turns the platform's own log storage on or off for the workspace, or for one project, app or service. " +
			"The closest setting wins: first the app or service, then its project, then the workspace.\n\n" +
			"~> With storage off, the platform does not keep new lines and they cannot be read back later. If no log receiver is on for them either, those logs are kept nowhere. " +
			"The provider does not check this. Lines stored before stay until their retention ends, and build logs are always stored.\n\n" +
			"Terraform changes unrelated resources in any order. When storage is turned off because the logs go elsewhere, add `depends_on` with the log receiver and every `on` below that scope, as in the example. " +
			"Storage is then turned off only after they are in place, and turned on again before they are destroyed. " +
			"While a receiver is replaced, storage stays off and new lines are kept nowhere.\n\n" +
			"Destroying the resource lets the project, app or service inherit again, and turns storage back on for the workspace. " +
			"Use one resource per scope: two for the same scope overwrite each other.\n\n" +
			"Logs of a free app or service are always stored, so setting its storage to `on` or `off` fails. So does `off` for a project whose apps and services are all free. " +
			"An `off` set before a downgrade to the free tier has no effect until an upgrade, which gives a warning.\n\n" +
			"The token must be a personal API token with the `workspace:integrations` permission; a workspace API token cannot hold it. The workspace scope also needs access to every project.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`workspace`, or the scope and its UUID in the form `app/uuid`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"scope": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "What the setting is for: `workspace`, `project`, `app` or `service`. Changing it replaces the setting.",
				Validators:          []validator.String{stringvalidator.OneOf("workspace", "project", "app", "service")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"scope_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "UUID of the project, app or service. Leave it out for the workspace. Changing it replaces the setting.",
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"value": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "`on` or `off`.",
				Validators:          []validator.String{stringvalidator.OneOf(logOn, logOff)},
			},
		},
	}
}

func (r *logStorageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = logStorageSchema()
}

func (r *logStorageResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, logStorageSchema(), 0)
}

func (r *logStorageResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config logStorageModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !knownString(config.Scope) {
		return
	}
	switch workspace := config.Scope.ValueString() == "workspace"; {
	case workspace && !config.ScopeID.IsNull():
		resp.Diagnostics.AddAttributeError(path.Root("scope_id"), "Unexpected scope_id", "The workspace scope takes no scope_id.")
	case !workspace && config.ScopeID.IsNull():
		resp.Diagnostics.AddAttributeError(path.Root("scope_id"), "Missing scope_id", fmt.Sprintf("The %s scope needs its UUID in scope_id.", config.Scope.ValueString()))
	}
}

func parseLogStorageID(id string) (logTarget, error) {
	if id == "workspace" {
		return logTarget{level: id}, nil
	}
	parts, err := splitID(id, 2)
	if err != nil || (parts[0] != "project" && parts[0] != "app" && parts[0] != "service") {
		return logTarget{}, fmt.Errorf("expected workspace, project/uuid, app/uuid or service/uuid")
	}
	return logTarget{level: parts[0], uuid: parts[1]}, nil
}

func (r *logStorageResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	target, err := parseLogStorageID(req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("scope"), target.level)...)
	if target.uuid != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("scope_id"), target.uuid)...)
	}
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func (m *logStorageModel) target() logTarget {
	return logTarget{level: m.Scope.ValueString(), uuid: m.ScopeID.ValueString()}
}

func (r *logStorageResource) write(ctx context.Context, m logStorageModel, value string) diag.Diagnostics {
	const summary = "Unable to set log storage"
	var diags diag.Diagnostics
	rows, err := findLogRows(ctx, r.client, "", []logTarget{m.target()})
	if err != nil {
		diags.AddError(summary, explainLogError(err).Error())
		return diags
	}
	row, found := rows[m.target()]
	if !found {
		if value != logInherit {
			diags.AddError(summary, fmt.Sprintf("The workspace has no %s with logs of its own.", m.target()))
		}
		return diags
	}
	_, err = r.client.LogRouting.Update(ctx, &lyngbak.UpdateLogRoutingRequest{Cells: []lyngbak.LogRoutingSetting{
		{Level: row.Level, UUID: row.UUID, Column: lyngbak.LogStorageColumn, Value: value},
	}})
	if err != nil {
		diags.AddError(summary, explainLogError(err).Error())
	}
	return diags
}

func (r *logStorageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan logStorageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.write(ctx, plan, plan.Value.ValueString())...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID = plan.Scope
	if !plan.ScopeID.IsNull() {
		plan.ID = types.StringValue(plan.Scope.ValueString() + "/" + plan.ScopeID.ValueString())
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *logStorageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state logStorageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rows, err := findLogRows(ctx, r.client, "", []logTarget{state.target()})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read log storage", explainLogError(err))...)
		return
	}
	row := rows[state.target()]
	cell := row.Cells[lyngbak.LogStorageColumn]
	if cell.Set == nil || *cell.Set == logInherit {
		resp.State.RemoveResource(ctx)
		return
	}
	state.Value = types.StringValue(*cell.Set)
	if row.Free && *cell.Set == logOff {
		resp.Diagnostics.AddAttributeWarning(path.Root("value"), "Free tier logs are always stored",
			fmt.Sprintf("%s (%s) is on the free tier, so its logs are stored although storage is set to off.", row.Name, state.target()))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *logStorageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan logStorageModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(r.write(ctx, plan, plan.Value.ValueString())...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *logStorageResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state logStorageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	value := logInherit
	if state.Scope.ValueString() == "workspace" {
		value = logOn
	}
	resp.Diagnostics.Append(r.write(ctx, state, value)...)
}
