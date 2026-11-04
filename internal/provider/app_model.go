package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

type appModel struct {
	ID               types.String   `tfsdk:"id"`
	ServiceName      types.String   `tfsdk:"service_name"`
	Name             types.String   `tfsdk:"name"`
	Label            types.String   `tfsdk:"label"`
	ProjectID        types.String   `tfsdk:"project_id"`
	ResourceID       types.String   `tfsdk:"resource_id"`
	Builder          types.String   `tfsdk:"builder"`
	RAMSize          types.Float64  `tfsdk:"ram_size"`
	CPUSize          types.Float64  `tfsdk:"cpu_size"`
	PrivateAccess    types.Bool     `tfsdk:"private_access"`
	ManageDNSRecords types.Bool     `tfsdk:"manage_dns_records"`
	Maintenance      types.Bool     `tfsdk:"maintenance"`
	AllowConnections types.Bool     `tfsdk:"allow_connections"`
	Running          types.Bool     `tfsdk:"running"`
	State            types.String   `tfsdk:"state"`
	InternalURL      types.String   `tfsdk:"internal_url"`
	PublicURL        types.String   `tfsdk:"public_url"`
	RegionCode       types.String   `tfsdk:"region_code"`
	WaitForRunning   types.Bool     `tfsdk:"wait_for_running"`
	Timeouts         timeouts.Value `tfsdk:"timeouts"`

	Deployment                *deploymentModel  `tfsdk:"deployment"`
	HealthCheck               *healthCheckModel `tfsdk:"health_check"`
	Scaling                   *scalingModel     `tfsdk:"scaling"`
	BasicAuth                 *basicAuthModel   `tfsdk:"basic_auth"`
	ProjectVariablesEnabled   types.Bool        `tfsdk:"project_variables_enabled"`
	ProjectSecretFilesEnabled types.Bool        `tfsdk:"project_secret_files_enabled"`
	DeployOnSourceChange      types.Bool        `tfsdk:"deploy_on_source_change"`

	Env             types.Map `tfsdk:"env"`
	SecretFiles     types.Map `tfsdk:"secret_files"`
	SecretFileNames types.Map `tfsdk:"secret_file_names"`
	Ports           types.Set `tfsdk:"ports"`
	PortIDs         types.Map `tfsdk:"port_ids"`
	Domains         types.Set `tfsdk:"domains"`
	DomainIDs       types.Map `tfsdk:"domain_ids"`
	DomainDetails   types.Map `tfsdk:"domain_details"`
	Cronjobs        types.Map `tfsdk:"cronjobs"`
	CronjobIDs      types.Map `tfsdk:"cronjob_ids"`
}

func appRunning(state string) bool {
	return state != "stopped" && state != "stop_scheduled"
}

func appFromAPI(_ context.Context, a *lyngbak.App, m *appModel) diag.Diagnostics {
	m.ID = types.StringValue(a.UUID)
	m.ServiceName = types.StringValue(a.ServiceName)
	m.Name = types.StringValue(a.Name)
	m.Label = types.StringValue(a.Label)
	m.ProjectID = types.StringValue(a.ProjectID)
	m.ResourceID = types.StringValue(a.ResourceID)
	m.Builder = types.StringValue(a.Builder)
	m.RAMSize = types.Float64Value(a.RAMSize)
	m.CPUSize = types.Float64Value(a.CPUSize)
	m.PrivateAccess = types.BoolValue(a.PrivateAccess)
	m.ManageDNSRecords = types.BoolValue(a.ManageDNSRecords)
	m.Maintenance = types.BoolValue(a.Maintenance)
	m.AllowConnections = types.BoolValue(a.AllowConnections)
	m.Running = types.BoolValue(appRunning(a.State))
	m.State = types.StringValue(a.State)
	m.InternalURL = types.StringPointerValue(a.InternalURL)
	m.PublicURL = types.StringPointerValue(a.PublicURL)
	m.RegionCode = types.StringValue(a.Region.Code)
	if m.WaitForRunning.IsNull() {
		m.WaitForRunning = types.BoolValue(false)
	}
	appBlocksFromAPI(a, m)
	return nil
}

func appCreateRequest(_ context.Context, m appModel) (*lyngbak.CreateAppRequest, diag.Diagnostics) {
	out := &lyngbak.CreateAppRequest{
		Name:             m.ServiceName.ValueString(),
		Label:            m.Label.ValueString(),
		ProjectID:        m.ProjectID.ValueString(),
		ResourceID:       m.ResourceID.ValueString(),
		Builder:          m.Builder.ValueString(),
		RAMSize:          float64Ptr(m.RAMSize),
		CPUSize:          float64Ptr(m.CPUSize),
		PrivateAccess:    boolPtr(m.PrivateAccess),
		DeploymentMethod: "git_push",
		AppVars:          appEnvRequest(m.Env),
	}
	if m.Deployment != nil {
		out.DeploymentMethod = m.Deployment.Method.ValueString()
		out.DeploymentConfig = deploymentCreateConfig(*m.Deployment)
	}
	return out, nil
}

func appUpdateRequest(plan, state appModel) *lyngbak.UpdateAppRequest {
	out := &lyngbak.UpdateAppRequest{}
	if knownString(plan.Label) && !plan.Label.Equal(state.Label) {
		out.Label = plan.Label.ValueString()
	}
	if knownString(plan.ProjectID) && !plan.ProjectID.Equal(state.ProjectID) {
		out.ProjectID = plan.ProjectID.ValueString()
	}
	if knownString(plan.Builder) && !plan.Builder.Equal(state.Builder) {
		out.Builder = plan.Builder.ValueString()
	}
	if float64Changed(plan.RAMSize, state.RAMSize) {
		out.RAMSize = float64Ptr(plan.RAMSize)
	}
	if float64Changed(plan.CPUSize, state.CPUSize) {
		out.CPUSize = float64Ptr(plan.CPUSize)
	}
	if !plan.PrivateAccess.Equal(state.PrivateAccess) {
		out.PrivateAccess = boolPtr(plan.PrivateAccess)
	}
	if !plan.ManageDNSRecords.Equal(state.ManageDNSRecords) {
		out.ManageDNSRecords = boolPtr(plan.ManageDNSRecords)
	}
	if !plan.Maintenance.Equal(state.Maintenance) {
		out.Maintenance = boolPtr(plan.Maintenance)
	}
	return out
}
