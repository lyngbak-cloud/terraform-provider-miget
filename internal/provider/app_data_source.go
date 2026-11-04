package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ datasource.DataSourceWithConfigure        = &appDataSource{}
	_ datasource.DataSourceWithConfigValidators = &appDataSource{}
)

type appDataSource struct {
	dsBase
}

func newAppDataSource(providerType string) datasource.DataSource {
	return &appDataSource{dsBase{providerType: providerType, suffix: "_app"}}
}

type appDataSourceModel struct {
	ID               types.String  `tfsdk:"id"`
	Name             types.String  `tfsdk:"name"`
	ServiceName      types.String  `tfsdk:"service_name"`
	Label            types.String  `tfsdk:"label"`
	ProjectID        types.String  `tfsdk:"project_id"`
	ResourceID       types.String  `tfsdk:"resource_id"`
	Builder          types.String  `tfsdk:"builder"`
	RAMSize          types.Float64 `tfsdk:"ram_size"`
	CPUSize          types.Float64 `tfsdk:"cpu_size"`
	PrivateAccess    types.Bool    `tfsdk:"private_access"`
	ManageDNSRecords types.Bool    `tfsdk:"manage_dns_records"`
	Maintenance      types.Bool    `tfsdk:"maintenance"`
	AllowConnections types.Bool    `tfsdk:"allow_connections"`
	Running          types.Bool    `tfsdk:"running"`
	State            types.String  `tfsdk:"state"`
	InternalURL      types.String  `tfsdk:"internal_url"`
	PublicURL        types.String  `tfsdk:"public_url"`
	RegionCode       types.String  `tfsdk:"region_code"`
}

func (d *appDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *appDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Miget app by ID or full name.",
		Attributes: map[string]schema.Attribute{
			"id":                 schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "App UUID. Set exactly one of `id` or `name`."},
			"name":               schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Full app name including the API-assigned suffix, for example `web-ab12c`. Set exactly one of `id` or `name`."},
			"service_name":       schema.StringAttribute{Computed: true, MarkdownDescription: "Service name the app was created with."},
			"label":              schema.StringAttribute{Computed: true, MarkdownDescription: "Display label."},
			"project_id":         schema.StringAttribute{Computed: true, MarkdownDescription: "UUID of the project the app belongs to."},
			"resource_id":        schema.StringAttribute{Computed: true, MarkdownDescription: "UUID of the compute resource the app runs on."},
			"builder":            schema.StringAttribute{Computed: true, MarkdownDescription: "Build strategy: `auto`, `dockerfile` or `custom`."},
			"ram_size":           schema.Float64Attribute{Computed: true, MarkdownDescription: "RAM per instance, in MiB."},
			"cpu_size":           schema.Float64Attribute{Computed: true, MarkdownDescription: "CPU per instance, in cores."},
			"private_access":     schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the app is restricted to private access."},
			"manage_dns_records": schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether DNS records for custom domains are managed automatically."},
			"maintenance":        schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether maintenance mode is on."},
			"allow_connections":  schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether other apps on the same compute resource may connect to this app."},
			"running":            schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether the app is running, that is, its state is not `stopped` or `stop_scheduled`."},
			"state":              schema.StringAttribute{Computed: true, MarkdownDescription: "App state, for example `assigned`, `started` or `stopped`."},
			"internal_url":       schema.StringAttribute{Computed: true, MarkdownDescription: "Internal service URL (`host:port`) for app-to-app connections."},
			"public_url":         schema.StringAttribute{Computed: true, MarkdownDescription: "Platform-assigned public URL."},
			"region_code":        schema.StringAttribute{Computed: true, MarkdownDescription: "Region code of the compute resource."},
		},
	}
}

func (d *appDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg appDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found *lyngbak.App
	if !cfg.ID.IsNull() {
		got, err := d.client.Apps.Get(ctx, cfg.ID.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to read app", err)...)
			return
		}
		found = got
	} else {
		all, err := d.client.Apps.List(ctx)
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to list apps", err)...)
			return
		}
		var matches []lyngbak.App
		for _, a := range all {
			if a.Name == cfg.Name.ValueString() {
				matches = append(matches, a)
			}
		}
		if len(matches) != 1 {
			resp.Diagnostics.AddError("Unable to find app", fmt.Sprintf("expected exactly one app named %q, found %d", cfg.Name.ValueString(), len(matches)))
			return
		}
		found = &matches[0]
	}
	var m appModel
	resp.Diagnostics.Append(appFromAPI(ctx, found, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out := appDataSourceModel{
		ID:               m.ID,
		Name:             m.Name,
		ServiceName:      m.ServiceName,
		Label:            m.Label,
		ProjectID:        m.ProjectID,
		ResourceID:       m.ResourceID,
		Builder:          m.Builder,
		RAMSize:          m.RAMSize,
		CPUSize:          m.CPUSize,
		PrivateAccess:    m.PrivateAccess,
		ManageDNSRecords: m.ManageDNSRecords,
		Maintenance:      m.Maintenance,
		AllowConnections: m.AllowConnections,
		Running:          m.Running,
		State:            m.State,
		InternalURL:      m.InternalURL,
		PublicURL:        m.PublicURL,
		RegionCode:       m.RegionCode,
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}
