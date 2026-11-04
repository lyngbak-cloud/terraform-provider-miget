package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var _ datasource.DataSourceWithConfigure = &componentsDataSource{}

type componentsDataSource struct {
	dsBase
}

func newComponentsDataSource(providerType string) datasource.DataSource {
	return &componentsDataSource{dsBase{providerType: providerType, suffix: "_components"}}
}

type componentsListModel struct {
	ID    types.String     `tfsdk:"id"`
	Items []componentModel `tfsdk:"components"`
}

type componentModel struct {
	Name      types.String `tfsdk:"name"`
	CodeName  types.String `tfsdk:"code_name"`
	UnitPrice types.Int64  `tfsdk:"unit_price"`
}

func componentsFromAPI(in []lyngbak.Component) []componentModel {
	out := make([]componentModel, 0, len(in))
	for _, c := range in {
		out = append(out, componentModel{Name: types.StringValue(c.Name), CodeName: types.StringValue(c.CodeName), UnitPrice: types.Int64Value(c.UnitPrice)})
	}
	return out
}

func (d *componentsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists the additional resource components (extra RAM, CPU, disk).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Data source identifier, equal to the data source type name."},
			"components": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Available components.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"name":       schema.StringAttribute{Computed: true, MarkdownDescription: "Component display name."},
					"code_name":  schema.StringAttribute{Computed: true, MarkdownDescription: "Component code name, for example `dev_ram`."},
					"unit_price": schema.Int64Attribute{Computed: true, MarkdownDescription: "Price per unit in cents."},
				}},
			},
		},
	}
}

func (d *componentsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	items, err := d.client.Components.List(ctx)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to list components", err)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &componentsListModel{ID: types.StringValue(d.providerType + d.suffix), Items: componentsFromAPI(items)})...)
}
