package provider

import (
	"context"
	"time"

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
	_ resource.ResourceWithConfigure      = &serviceResource{}
	_ resource.ResourceWithImportState    = &serviceResource{}
	_ resource.ResourceWithMoveState      = &serviceResource{}
	_ resource.ResourceWithModifyPlan     = &serviceResource{}
	_ resource.ResourceWithValidateConfig = &serviceResource{}
)

type serviceResource struct {
	base
}

func newServiceResource(providerType string) resource.Resource {
	return &serviceResource{base{providerType: providerType, suffix: "_service"}}
}

type serviceModel struct {
	dataStoreModel
	ServiceType          types.String `tfsdk:"service_type"`
	ProjectID            types.String `tfsdk:"project_id"`
	ResourceID           types.String `tfsdk:"resource_id"`
	EnvironmentVariables types.Bool   `tfsdk:"environment_variables"`
}

var serviceUnsupported = map[string][]string{
	"postgres":       {"mount_point", "storage_access"},
	"shared_storage": {"postgres_version", "ram_size", "cpu_size", "public_access", "instances", "backup_enabled", "scheduled_backup", "environment_variables"},
}

func serviceSchema() schema.Schema {
	attrs := dataStoreAttributes("service")
	attrs["id"] = schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: "Service UUID.",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	attrs["service_type"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: "Service type: `postgres` or `shared_storage`. Changing it replaces the service.",
		Validators:          []validator.String{stringvalidator.OneOf("postgres", "shared_storage")},
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["project_id"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: "Project UUID. Changing it moves the service to the other project in place.",
	}
	attrs["resource_id"] = schema.StringAttribute{
		Required:            true,
		MarkdownDescription: "UUID of the compute resource the service runs on. Changing it replaces the service.",
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["mount_point"] = replaceComputedString("Default container mount path of the shared storage, for example `/data`; apps mount it there unless a mount sets its own. Required for `shared_storage` (the API rejects the request without it); not supported for `postgres`. Changing it replaces the service.")
	attrs["storage_access"] = replaceComputedString("Storage access mode. Shared storage is always `RWX`. Changing it replaces the service. Shared storage only.", stringvalidator.OneOf("RWX"))
	attrs["environment_variables"] = schema.BoolAttribute{
		Optional:            true,
		MarkdownDescription: "Add the connection variables to the project's environment. Only applied when the service is created; changing it later has no effect on the service. Write-only: the API does not return it, so it is kept from the configuration and is empty after import. PostgreSQL only.",
	}
	return schema.Schema{
		MarkdownDescription: "Manages a Miget service: a standalone PostgreSQL database or a shared storage volume that apps mount with the `_service_mount` resource.",
		Attributes:          attrs,
		Blocks:              dataStoreBlocks(),
	}
}

func (r *serviceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = serviceSchema()
}

func (r *serviceResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, serviceSchema(), 0)
}

func (r *serviceResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	resp.Diagnostics.Append(validateDataStore(req.Config, "service", "service_type", serviceUnsupported)...)
	c := newDataStoreConfig(req.Config)
	if kind, ok := c.str("service_type"); ok && kind == "shared_storage" {
		if v, present := c["mount_point"]; present && v.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("mount_point"), "Missing mount_point", "mount_point is required for shared_storage services")
		}
	}
}

func (r *serviceResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planConnectionDetails(ctx, req, resp)
}

func (m serviceModel) createRequest() *lyngbak.CreateServiceRequest {
	return &lyngbak.CreateServiceRequest{
		ServiceType:          m.ServiceType.ValueString(),
		ProjectID:            m.ProjectID.ValueString(),
		ResourceID:           m.ResourceID.ValueString(),
		Label:                m.Label.ValueString(),
		RAMSize:              float64Ptr(m.RAMSize),
		DiskSize:             float64Ptr(m.DiskSize),
		CPUSize:              float64Ptr(m.CPUSize),
		PostgresVersion:      m.PostgresVersion.ValueString(),
		PublicAccess:         boolString(m.PublicAccess),
		EnvironmentVariables: boolPtr(m.EnvironmentVariables),
		Instances:            int64Ptr(m.Instances),
		CreationMode:         m.CreationMode.ValueString(),
		ExternalHost:         m.ExternalHost.ValueString(),
		ExternalPort:         int64Ptr(m.ExternalPort),
		AuthType:             m.AuthType.ValueString(),
		ReplicationUsername:  m.ReplicationUsername.ValueString(),
		ReplicationPassword:  m.ReplicationPassword.ValueString(),
		CACrt:                m.CACrt.ValueString(),
		TLSCrt:               m.TLSCrt.ValueString(),
		TLSKey:               m.TLSKey.ValueString(),
		S3Enabled:            boolString(m.S3Enabled),
		S3Endpoint:           m.S3Endpoint.ValueString(),
		S3Bucket:             m.S3Bucket.ValueString(),
		S3Path:               m.S3Path.ValueString(),
		S3AccessKey:          m.S3AccessKey.ValueString(),
		S3SecretKey:          m.S3SecretKey.ValueString(),
		S3ServerName:         m.S3ServerName.ValueString(),
		MountPoint:           m.MountPoint.ValueString(),
		StorageAccess:        m.StorageAccess.ValueString(),
	}
}

func (m *serviceModel) fill(ctx context.Context, s *lyngbak.Service, cpu types.Float64, backup types.Bool) diag.Diagnostics {
	m.ID = types.StringValue(s.UUID)
	m.ServiceType = types.StringValue(s.ServiceType)
	m.ProjectID = types.StringValue(s.ProjectID)
	m.ResourceID = types.StringValue(s.ResourceID)
	m.Label = types.StringValue(s.Label)
	m.Name = types.StringValue(s.Name)
	m.State = types.StringValue(s.State)
	m.RAMSize = types.Float64Value(s.RAMSize)
	m.DiskSize = types.Float64Value(s.DiskSize)
	m.CPUSize = cpu
	m.BackupEnabled = backup
	m.ScheduledBackup = stringOrNull(s.ScheduledBackup)
	m.PublicAccess = types.BoolPointerValue(s.PublicAccess)
	m.Instances = int64FromAPI(s.Instances)
	m.PostgresVersion = stringOrNull(s.PostgresVersion)
	m.MountPoint = stringOrNull(s.MountPoint)
	m.StorageAccess = types.StringNull()
	if s.ServiceType == "shared_storage" {
		m.StorageAccess = types.StringValue("RWX")
	}
	external := false
	for _, a := range s.Addons {
		if v, _ := a.Settings["external_replica"].(bool); v {
			external = true
		}
	}
	m.CreationMode = creationMode(external)
	var diags diag.Diagnostics
	m.ConnectionDetails, diags = connectionDetailsValue(ctx, s.ConnectionDetails)
	return diags
}

func (r *serviceResource) normalized(ctx context.Context, prior serviceModel, s *lyngbak.Service) (serviceModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	resourceID := func(context.Context) (string, error) { return s.ResourceID, nil }
	cpu, backup, err := normalizeFreePlan(ctx, r.client, resourceID, prior.CPUSize, s.CPUSize, prior.BackupEnabled, s.BackupEnabled)
	if err != nil {
		diags.Append(diagFromError("Unable to read the service's plan", err)...)
		return prior, diags
	}
	m := prior
	diags.Append(m.fill(ctx, s, cpu, backup)...)
	return m, diags
}

func (r *serviceResource) wait(ctx context.Context, timeout time.Duration, id string) error {
	return waitDataStore(ctx, timeout, "service", id, func(ctx context.Context) (string, error) {
		s, err := r.client.Services.Get(ctx, id)
		if err != nil {
			return "", err
		}
		return s.State, nil
	})
}

func (r *serviceResource) converge(ctx context.Context, timeout time.Duration, id string, plan, current serviceModel) (serviceModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	u, changed := plan.updateRequest(current.dataStoreModel)
	body := lyngbak.UpdateServiceRequest{
		Label: u.Label, RAMSize: u.RAMSize, DiskSize: u.DiskSize, CPUSize: u.CPUSize,
		PublicAccess: u.PublicAccess, BackupEnabled: u.BackupEnabled, ScheduledBackup: u.ScheduledBackup, Instances: u.Instances,
	}
	if knownChanged(plan.ProjectID, current.ProjectID) {
		body.ProjectID, changed = plan.ProjectID.ValueString(), true
	}
	if changed {
		if _, err := r.client.Services.Update(ctx, id, &body); err != nil {
			diags.Append(diagFromUpdateError("Unable to update service", err)...)
			return current, diags
		}
		if stateReady(current.State) {
			if err := r.wait(ctx, timeout, id); err != nil {
				diags.AddError("Service did not become ready", err.Error())
				return current, diags
			}
		}
	}
	final, err := r.client.Services.Get(ctx, id)
	if err != nil {
		diags.Append(diagFromError("Unable to read service", err)...)
		return current, diags
	}
	return r.normalized(ctx, plan, final)
}

func (r *serviceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serviceModel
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
	created, err := r.client.Services.Create(ctx, plan.createRequest())
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create service", err)...)
		return
	}
	saved, diags := r.normalized(ctx, plan, created)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.wait(ctx, timeout, created.UUID); err != nil {
		resp.Diagnostics.AddError("Service did not become ready", err.Error())
		return
	}
	current, err := r.client.Services.Get(ctx, created.UUID)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read service", err)...)
		return
	}
	now, diags := r.normalized(ctx, plan, current)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	final, diags := r.converge(ctx, timeout, created.UUID, plan, now)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &final)...)
}

func (r *serviceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serviceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.Services.Get(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read service", err)...)
		return
	}
	next, diags := r.normalized(ctx, state, got)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
}

func (r *serviceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state serviceModel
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
	final, diags := r.converge(ctx, timeout, state.ID.ValueString(), plan, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &final)...)
}

func (r *serviceResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serviceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if err := r.client.Services.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete service", err)...)
		return
	}
	err := waitGone(ctx, timeout, func(ctx context.Context) error {
		_, err := r.client.Services.Get(ctx, id)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Service was not deleted", err.Error())
	}
}
