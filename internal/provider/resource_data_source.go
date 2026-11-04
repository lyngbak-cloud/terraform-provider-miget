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
	_ datasource.DataSourceWithConfigure        = &resourceDataSource{}
	_ datasource.DataSourceWithConfigValidators = &resourceDataSource{}
)

type resourceDataSource struct {
	dsBase
}

func newResourceDataSource(providerType string) datasource.DataSource {
	return &resourceDataSource{dsBase{providerType: providerType, suffix: "_resource"}}
}

type resourceDataSourceModel struct {
	ID            types.String  `tfsdk:"id"`
	Name          types.String  `tfsdk:"name"`
	PlanCodeName  types.String  `tfsdk:"plan_code_name"`
	RegionCode    types.String  `tfsdk:"region_code"`
	Components    types.List    `tfsdk:"components"`
	Labels        types.Set     `tfsdk:"labels"`
	State         types.String  `tfsdk:"state"`
	TotalRAMSize  types.Float64 `tfsdk:"total_ram_size"`
	TotalCPUSize  types.Float64 `tfsdk:"total_cpu_size"`
	TotalDiskSize types.Float64 `tfsdk:"total_disk_size"`
}

func (d *resourceDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *resourceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Miget compute resource by ID or name.",
		Attributes: map[string]schema.Attribute{
			"id":             schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Resource UUID. Set exactly one of `id` or `name`."},
			"name":           schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Resource name. Set exactly one of `id` or `name`."},
			"plan_code_name": schema.StringAttribute{Computed: true, MarkdownDescription: "Plan code name."},
			"region_code":    schema.StringAttribute{Computed: true, MarkdownDescription: "Region code."},
			"components": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Extra components.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"code_name": schema.StringAttribute{Computed: true, MarkdownDescription: "Component code name."},
					"quantity":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Total number of units of the component."},
				}},
			},
			"labels":          schema.SetAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: "Resource labels."},
			"state":           schema.StringAttribute{Computed: true, MarkdownDescription: "Resource state, for example `active`."},
			"total_ram_size":  schema.Float64Attribute{Computed: true, MarkdownDescription: "Total RAM, in MiB."},
			"total_cpu_size":  schema.Float64Attribute{Computed: true, MarkdownDescription: "Total CPU, in cores."},
			"total_disk_size": schema.Float64Attribute{Computed: true, MarkdownDescription: "Total disk, in GiB."},
		},
	}
}

func (d *resourceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg resourceDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var res *lyngbak.Resource
	if !cfg.ID.IsNull() {
		got, err := d.client.Resources.Get(ctx, cfg.ID.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to read resource", err)...)
			return
		}
		res = got
	} else {
		all, err := d.client.Resources.List(ctx)
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to list resources", err)...)
			return
		}
		var matches []lyngbak.Resource
		for _, r := range all {
			if r.Name == cfg.Name.ValueString() {
				matches = append(matches, r)
			}
		}
		if len(matches) != 1 {
			resp.Diagnostics.AddError("Unable to find resource", fmt.Sprintf("expected exactly one resource named %q, found %d", cfg.Name.ValueString(), len(matches)))
			return
		}
		res = &matches[0]
	}
	labels := res.Labels
	if labels == nil {
		labels = []string{}
	}
	comps := make([]resourceComponentModel, 0, len(res.ComponentQuantities))
	for _, c := range res.ComponentQuantities {
		comps = append(comps, resourceComponentModel{CodeName: types.StringValue(c.CodeName), Quantity: types.Int64Value(c.Quantity)})
	}
	out := resourceDataSourceModel{
		ID:            types.StringValue(res.UUID),
		Name:          types.StringValue(res.Name),
		PlanCodeName:  types.StringValue(res.Plan.CodeName),
		RegionCode:    types.StringValue(res.RegionCode),
		State:         types.StringValue(res.State),
		TotalRAMSize:  types.Float64Value(res.TotalRAMSize),
		TotalCPUSize:  types.Float64Value(res.TotalCPUSize),
		TotalDiskSize: types.Float64Value(res.TotalDiskSize),
	}
	var diags = resp.Diagnostics
	out.Labels, diags = types.SetValueFrom(ctx, types.StringType, labels)
	resp.Diagnostics.Append(diags...)
	out.Components, diags = types.ListValueFrom(ctx, componentObjectType, comps)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}
