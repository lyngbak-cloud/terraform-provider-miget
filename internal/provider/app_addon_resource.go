package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	_ resource.ResourceWithConfigure      = &appAddonResource{}
	_ resource.ResourceWithImportState    = &appAddonResource{}
	_ resource.ResourceWithMoveState      = &appAddonResource{}
	_ resource.ResourceWithModifyPlan     = &appAddonResource{}
	_ resource.ResourceWithValidateConfig = &appAddonResource{}
)

type appAddonResource struct {
	base
}

func newAppAddonResource(providerType string) resource.Resource {
	return &appAddonResource{base{providerType: providerType, suffix: "_app_addon"}}
}

type appAddonModel struct {
	dataStoreModel
	AppID         types.String `tfsdk:"app_id"`
	Type          types.String `tfsdk:"type"`
	MySQLVersion  types.String `tfsdk:"mysql_version"`
	ValkeyVersion types.String `tfsdk:"valkey_version"`
	SubPath       types.String `tfsdk:"sub_path"`
	ServiceID     types.Int64  `tfsdk:"service_id"`
	UUID          types.String `tfsdk:"uuid"`
}

var addonUnsupported = map[string][]string{
	"postgres": {"mysql_version", "valkey_version", "mount_point", "storage_access", "sub_path", "service_id"},
	"mysql":    {"postgres_version", "valkey_version", "instances", "backup_enabled", "scheduled_backup", "mount_point", "storage_access", "sub_path", "service_id"},
	"valkey":   {"postgres_version", "mysql_version", "instances", "backup_enabled", "scheduled_backup", "mount_point", "storage_access", "sub_path", "service_id"},
	"storage":  {"postgres_version", "mysql_version", "valkey_version", "ram_size", "cpu_size", "public_access", "instances", "backup_enabled", "scheduled_backup"},
}

func appAddonSchema() schema.Schema {
	attrs := dataStoreAttributes("add-on")
	attrs["id"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "Identifier in the form `app_id/addon_uuid`.",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	attrs["uuid"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "The add-on UUID, used by VPC attachments.",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	attrs["app_id"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: "App UUID. Changing it replaces the add-on.",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["type"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: "Add-on type: `postgres`, `mysql`, `valkey` or `storage`. Changing it replaces the add-on.",
		Validators:          []validator.String{stringvalidator.OneOf("postgres", "mysql", "valkey", "storage")},
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["mysql_version"] = replaceComputedString("MySQL version. Changing it replaces the add-on. MySQL only.")
	attrs["valkey_version"] = replaceComputedString("Valkey version, `7` or `7.2`. Changing it replaces the add-on. Valkey only.")
	attrs["mount_point"] = computedString("Container mount path, for example `/data`. Storage only. The API cannot change it in place, so a change is refused at plan time. To recreate the volume at a new path, which deletes its data, taint the resource first.")
	attrs["sub_path"] = replaceComputedString("Subdirectory of the volume to mount instead of its root, for example `media/uploads`. RWX storage only. Changing it replaces the add-on.")
	attrs["service_id"] = schema.Int64Attribute{
		Optional: true, Computed: true,
		MarkdownDescription: "Numeric ID of the shared storage service a storage add-on is mounted from. Changing it replaces the add-on. Creation does not wait for such an add-on to become ready, because the platform mounts it only once the app is deployed. The access mode is then always `RWX`, so `storage_access` cannot be set with it. Prefer the `_service_mount` resource.",
		PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown(), int64planmodifier.RequiresReplace()},
	}
	return schema.Schema{
		MarkdownDescription: "Manages an add-on of a Miget app: a PostgreSQL, MySQL or Valkey database, or a storage volume. The platform injects the connection URL into the app as `<NAME>_URL` and, when not already set, `DATABASE_URL` (`REDIS_URL` for Valkey); the app's inline `env` ignores these variables.",
		Attributes:          attrs,
		Blocks:              dataStoreBlocks(),
	}
}

func (r *appAddonResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = appAddonSchema()
}

func (r *appAddonResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, appAddonSchema(), 0)
}

func (r *appAddonResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importAppChild(ctx, req, resp, "")
}

func (r *appAddonResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	resp.Diagnostics.Append(validateDataStore(req.Config, "add-on", "type", addonUnsupported)...)
	c := newDataStoreConfig(req.Config)
	if c.set("service_id") && c.set("storage_access") {
		resp.Diagnostics.AddAttributeError(path.Root("storage_access"), "Unsupported attribute", "`storage_access` cannot be set with `service_id`: a storage add-on mounted from a service is always `RWX`.")
	}
}

func (r *appAddonResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planConnectionDetails(ctx, req, resp)
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("mount_point"), &plan)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("mount_point"), &state)...)
	if knownChanged(plan, state) {
		resp.Diagnostics.AddAttributeError(path.Root("mount_point"), "Mount point cannot change in place",
			fmt.Sprintf("The API cannot move this storage add-on from %s to %s in place. To recreate the volume at the new path, which deletes its data, run `terraform taint` on this resource first.", state.ValueString(), plan.ValueString()))
	}
}

func (m appAddonModel) createRequest() *lyngbak.CreateAppAddonRequest {
	return &lyngbak.CreateAppAddonRequest{
		Type:                m.Type.ValueString(),
		Label:               m.Label.ValueString(),
		RAMSize:             float64Ptr(m.RAMSize),
		DiskSize:            float64Ptr(m.DiskSize),
		CPUSize:             float64Ptr(m.CPUSize),
		PostgresVersion:     m.PostgresVersion.ValueString(),
		MySQLVersion:        m.MySQLVersion.ValueString(),
		ValkeyVersion:       m.ValkeyVersion.ValueString(),
		PublicAccess:        boolString(m.PublicAccess),
		Instances:           int64Ptr(m.Instances),
		CreationMode:        m.CreationMode.ValueString(),
		ExternalHost:        m.ExternalHost.ValueString(),
		ExternalPort:        int64Ptr(m.ExternalPort),
		AuthType:            m.AuthType.ValueString(),
		ReplicationUsername: m.ReplicationUsername.ValueString(),
		ReplicationPassword: m.ReplicationPassword.ValueString(),
		CACrt:               m.CACrt.ValueString(),
		TLSCrt:              m.TLSCrt.ValueString(),
		TLSKey:              m.TLSKey.ValueString(),
		S3Enabled:           boolString(m.S3Enabled),
		S3Endpoint:          m.S3Endpoint.ValueString(),
		S3Bucket:            m.S3Bucket.ValueString(),
		S3Path:              m.S3Path.ValueString(),
		S3AccessKey:         m.S3AccessKey.ValueString(),
		S3SecretKey:         m.S3SecretKey.ValueString(),
		S3ServerName:        m.S3ServerName.ValueString(),
		ServiceID:           int64Ptr(m.ServiceID),
		MountPoint:          m.MountPoint.ValueString(),
		StorageAccess:       m.StorageAccess.ValueString(),
		SubPath:             m.SubPath.ValueString(),
	}
}

func settingString(s map[string]any, k string) types.String {
	if v, ok := s[k].(string); ok && v != "" {
		return types.StringValue(v)
	}
	return types.StringNull()
}

func settingBool(s map[string]any, k string) types.Bool {
	if v, ok := s[k].(bool); ok {
		return types.BoolValue(v)
	}
	return types.BoolNull()
}

func creationMode(external bool) types.String {
	if external {
		return types.StringValue("external_replica")
	}
	return types.StringValue("fresh")
}

func (m *appAddonModel) fill(ctx context.Context, a *lyngbak.Addon, cpu types.Float64, backup types.Bool) diag.Diagnostics {
	s := a.Settings
	m.Type = types.StringValue(a.Type)
	m.Label = types.StringValue(a.Label)
	m.Name = types.StringValue(a.Name)
	m.State = types.StringValue(a.State)
	m.RAMSize = types.Float64Value(a.RAMSize)
	m.DiskSize = types.Float64Value(a.DiskSize)
	m.CPUSize = cpu
	m.BackupEnabled = backup
	m.ScheduledBackup = stringOrNull(a.ScheduledBackup)
	m.PublicAccess = settingBool(s, "public_access")
	m.Instances = types.Int64Null()
	m.PostgresVersion, m.MySQLVersion, m.ValkeyVersion = types.StringNull(), types.StringNull(), types.StringNull()
	switch a.Type {
	case "postgres":
		m.PostgresVersion = settingString(s, "version")
		m.Instances = types.Int64Value(1)
		if n, ok := s["instances"].(float64); ok && n > 0 {
			m.Instances = types.Int64Value(int64(n))
		}
	case "mysql":
		m.MySQLVersion = settingString(s, "version")
	case "valkey":
		m.ValkeyVersion = settingString(s, "version")
	}
	m.MountPoint = settingString(s, "mount_point")
	m.StorageAccess = settingString(s, "access_type")
	m.SubPath = settingString(s, "sub_path")
	m.ServiceID = types.Int64PointerValue(a.ServiceID)
	ext, _ := s["external_replica"].(bool)
	m.CreationMode = creationMode(ext)
	var diags diag.Diagnostics
	m.ConnectionDetails, diags = connectionDetailsValue(ctx, a.ConnectionDetails)
	return diags
}

func (r *appAddonResource) normalized(ctx context.Context, appID string, prior appAddonModel, a *lyngbak.Addon) (appAddonModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	resourceID := func(ctx context.Context) (string, error) {
		app, err := r.client.Apps.Get(ctx, appID)
		if err != nil {
			return "", err
		}
		return app.ResourceID, nil
	}
	cpu, backup, err := normalizeFreePlan(ctx, r.client, resourceID, prior.CPUSize, a.CPUSize, prior.BackupEnabled, a.BackupEnabled)
	if err != nil {
		diags.Append(diagFromError("Unable to read the add-on's plan", err)...)
		return prior, diags
	}
	m := prior
	m.ID = types.StringValue(appID + "/" + a.UUID)
	m.UUID = types.StringValue(a.UUID)
	m.AppID = types.StringValue(appID)
	diags.Append(m.fill(ctx, a, cpu, backup)...)
	return m, diags
}

func (r *appAddonResource) wait(ctx context.Context, timeout time.Duration, appID, uuid string) error {
	return waitDataStore(ctx, timeout, "add-on", uuid, func(ctx context.Context) (string, error) {
		a, err := r.client.Addons.Get(ctx, appID, uuid)
		if err != nil {
			return "", err
		}
		return a.State, nil
	})
}

func (r *appAddonResource) converge(ctx context.Context, timeout time.Duration, appID, uuid string, plan, current appAddonModel) (appAddonModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	if u, changed := plan.updateRequest(current.dataStoreModel); changed {
		if _, err := r.client.Addons.Update(ctx, appID, uuid, &u); err != nil {
			diags.Append(diagFromUpdateError("Unable to update add-on", err)...)
			return current, diags
		}
		if stateReady(current.State) {
			if err := r.wait(ctx, timeout, appID, uuid); err != nil {
				diags.AddError("Add-on did not become ready", err.Error())
				return current, diags
			}
		}
	}
	final, err := r.client.Addons.Get(ctx, appID, uuid)
	if err != nil {
		diags.Append(diagFromError("Unable to read add-on", err)...)
		return current, diags
	}
	return r.normalized(ctx, appID, plan, final)
}

func (r *appAddonResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan appAddonModel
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
	appID := plan.AppID.ValueString()
	created, err := r.client.Addons.Create(ctx, appID, plan.createRequest())
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create add-on", err)...)
		return
	}
	saved, diags := r.normalized(ctx, appID, plan, created)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Type.ValueString() != "storage" || plan.ServiceID.IsNull() {
		if err := r.wait(ctx, timeout, appID, created.UUID); err != nil {
			resp.Diagnostics.AddError("Add-on did not become ready", err.Error())
			return
		}
	}
	current, err := r.client.Addons.Get(ctx, appID, created.UUID)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read add-on", err)...)
		return
	}
	now, diags := r.normalized(ctx, appID, plan, current)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	final, diags := r.converge(ctx, timeout, appID, created.UUID, plan, now)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &final)...)
}

func (r *appAddonResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state appAddonModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read add-on", err.Error())
		return
	}
	got, err := r.client.Addons.Get(ctx, parts[0], parts[1])
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read add-on", err)...)
		return
	}
	next, diags := r.normalized(ctx, parts[0], state, got)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *appAddonResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state appAddonModel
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
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	parts, err := splitID(state.ID.ValueString(), 2)
	if err != nil {
		resp.Diagnostics.AddError("Unable to update add-on", err.Error())
		return
	}
	final, diags := r.converge(ctx, timeout, parts[0], parts[1], plan, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &final)...)
}

func (r *appAddonResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state appAddonModel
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
		resp.Diagnostics.AddError("Unable to delete add-on", err.Error())
		return
	}
	if err := r.client.Addons.Delete(ctx, parts[0], parts[1]); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete add-on", err)...)
		return
	}
	err = waitGone(ctx, timeout, func(ctx context.Context) error {
		_, err := r.client.Addons.Get(ctx, parts[0], parts[1])
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Add-on was not deleted", err.Error())
	}
}
