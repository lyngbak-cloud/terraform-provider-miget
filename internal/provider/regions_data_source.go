package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var _ datasource.DataSourceWithConfigure = &regionsDataSource{}

type regionsDataSource struct {
	dsBase
}

func newRegionsDataSource(providerType string) datasource.DataSource {
	return &regionsDataSource{dsBase{providerType: providerType, suffix: "_regions"}}
}

type regionsListModel struct {
	ID    types.String  `tfsdk:"id"`
	Items []regionModel `tfsdk:"regions"`
}

type regionModel struct {
	ID   types.Int64  `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
	Code types.String `tfsdk:"code"`
}

func regionsFromAPI(in []lyngbak.Region) []regionModel {
	out := make([]regionModel, 0, len(in))
	for _, r := range in {
		out = append(out, regionModel{ID: types.Int64Value(r.ID), Name: types.StringValue(r.Name), Code: types.StringValue(r.Code)})
	}
	return out
}

func (d *regionsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists the regions where resources can be deployed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Data source identifier, equal to the data source type name."},
			"regions": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Available regions.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":   schema.Int64Attribute{Computed: true, MarkdownDescription: "Numeric region ID."},
					"name": schema.StringAttribute{Computed: true, MarkdownDescription: "Region display name."},
					"code": schema.StringAttribute{Computed: true, MarkdownDescription: "Region code, for example `eu-east-1`."},
				}},
			},
		},
	}
}

func (d *regionsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	items, err := d.client.Regions.List(ctx)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to list regions", err)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &regionsListModel{ID: types.StringValue(d.providerType + d.suffix), Items: regionsFromAPI(items)})...)
}
