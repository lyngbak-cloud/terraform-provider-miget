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
	_ datasource.DataSourceWithConfigure        = &vpcDataSource{}
	_ datasource.DataSourceWithConfigValidators = &vpcDataSource{}
)

type vpcDataSource struct {
	dsBase
}

func newVPCDataSource(providerType string) datasource.DataSource {
	return &vpcDataSource{dsBase{providerType: providerType, suffix: "_vpc"}}
}

type vpcDataSourceModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Label           types.String `tfsdk:"label"`
	RegionCode      types.String `tfsdk:"region_code"`
	CIDRV4          types.String `tfsdk:"cidr_v4"`
	CIDRV6          types.String `tfsdk:"cidr_v6"`
	Status          types.String `tfsdk:"status"`
	ResolverV4      types.String `tfsdk:"resolver_v4"`
	VPNPoolV4       types.String `tfsdk:"vpn_pool_v4"`
	DefaultSubnetID types.String `tfsdk:"default_subnet_id"`
}

func (d *vpcDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *vpcDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Miget VPC by ID or name.",
		Attributes: map[string]schema.Attribute{
			"id":                schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "VPC UUID. Set exactly one of `id` or `name`."},
			"name":              schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "VPC name. Names are unique per region, so a name used in several regions matches more than one VPC and fails; use `id` then. Set exactly one of `id` or `name`."},
			"label":             schema.StringAttribute{Computed: true, MarkdownDescription: "Display label."},
			"region_code":       schema.StringAttribute{Computed: true, MarkdownDescription: "Region code of the VPC."},
			"cidr_v4":           schema.StringAttribute{Computed: true, MarkdownDescription: "IPv4 range."},
			"cidr_v6":           schema.StringAttribute{Computed: true, MarkdownDescription: "IPv6 range."},
			"status":            schema.StringAttribute{Computed: true, MarkdownDescription: "VPC status: `pending`, `active`, `failed` or `deleting`."},
			"resolver_v4":       schema.StringAttribute{Computed: true, MarkdownDescription: "Address of the VPC's DNS resolver."},
			"vpn_pool_v4":       schema.StringAttribute{Computed: true, MarkdownDescription: "IPv4 range VPN clients get their addresses from."},
			"default_subnet_id": schema.StringAttribute{Computed: true, MarkdownDescription: "UUID of the VPC's subnet named `default`, or null when it has none."},
		},
	}
}

func (d *vpcDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg vpcDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found *lyngbak.VPC
	if !cfg.ID.IsNull() {
		got, err := d.client.VPCs.Get(ctx, cfg.ID.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to read VPC", err)...)
			return
		}
		found = got
	} else {
		all, err := d.client.VPCs.List(ctx)
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to list VPCs", err)...)
			return
		}
		var matches []lyngbak.VPC
		for _, v := range all {
			if v.Name == cfg.Name.ValueString() {
				matches = append(matches, v)
			}
		}
		if len(matches) != 1 {
			resp.Diagnostics.AddError("Unable to find VPC", fmt.Sprintf("expected exactly one VPC named %q, found %d", cfg.Name.ValueString(), len(matches)))
			return
		}
		found = &matches[0]
	}
	subnets, err := d.client.VPCs.ListSubnets(ctx, found.UUID)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to list VPC subnets", err)...)
		return
	}
	var m vpcModel
	vpcFromAPI(&m, found, true)
	out := vpcDataSourceModel{
		ID:              m.ID,
		Name:            m.Name,
		Label:           types.StringPointerValue(found.Label),
		RegionCode:      m.RegionCode,
		CIDRV4:          m.CIDRV4,
		CIDRV6:          m.CIDRV6,
		Status:          m.Status,
		ResolverV4:      m.ResolverV4,
		VPNPoolV4:       m.VPNPoolV4,
		DefaultSubnetID: vpcDefaultSubnetID(found.Status, subnets, types.StringNull(), true),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}
