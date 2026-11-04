package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var _ datasource.DataSourceWithConfigure = &plansDataSource{}

type plansDataSource struct {
	dsBase
}

func newPlansDataSource(providerType string) datasource.DataSource {
	return &plansDataSource{dsBase{providerType: providerType, suffix: "_plans"}}
}

type plansListModel struct {
	ID    types.String `tfsdk:"id"`
	Items []planModel  `tfsdk:"plans"`
}

type planModel struct {
	Name        types.String  `tfsdk:"name"`
	CodeName    types.String  `tfsdk:"code_name"`
	Description types.String  `tfsdk:"description"`
	PlanType    types.String  `tfsdk:"plan_type"`
	RAMSize     types.Float64 `tfsdk:"ram_size"`
	DiskSize    types.Float64 `tfsdk:"disk_size"`
	CPUSize     types.Float64 `tfsdk:"cpu_size"`
	UnitPrice   types.Int64   `tfsdk:"unit_price"`
}

func plansFromAPI(in []lyngbak.Plan) []planModel {
	out := make([]planModel, 0, len(in))
	for _, p := range in {
		out = append(out, planModel{
			Name:        types.StringValue(p.Name),
			CodeName:    types.StringValue(p.CodeName),
			Description: types.StringValue(p.Description),
			PlanType:    types.StringValue(p.PlanType),
			RAMSize:     types.Float64Value(p.RAMSize),
			DiskSize:    types.Float64Value(p.DiskSize),
			CPUSize:     types.Float64Value(p.CPUSize),
			UnitPrice:   types.Int64Value(p.UnitPrice),
		})
	}
	return out
}

func (d *plansDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists the billing plans.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Data source identifier, equal to the data source type name."},
			"plans": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Available plans.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":        schema.StringAttribute{Computed: true, MarkdownDescription: "Plan display name."},
					"code_name":   schema.StringAttribute{Computed: true, MarkdownDescription: "Plan code name, for example `miget_hobby_0`."},
					"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Plan description."},
					"plan_type":   schema.StringAttribute{Computed: true, MarkdownDescription: "Plan type."},
					"ram_size":    schema.Float64Attribute{Computed: true, MarkdownDescription: "RAM size in bytes."},
					"disk_size":   schema.Float64Attribute{Computed: true, MarkdownDescription: "Disk size in bytes."},
					"cpu_size":    schema.Float64Attribute{Computed: true, MarkdownDescription: "CPU size in cores."},
					"unit_price":  schema.Int64Attribute{Computed: true, MarkdownDescription: "Price per billing period in cents."},
				}},
			},
		},
	}
}

func (d *plansDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	items, err := d.client.Plans.List(ctx)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to list plans", err)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plansListModel{ID: types.StringValue(d.providerType + d.suffix), Items: plansFromAPI(items)})...)
}
