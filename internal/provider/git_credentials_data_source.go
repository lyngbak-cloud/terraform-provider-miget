package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var _ datasource.DataSourceWithConfigure = &gitCredentialsDataSource{}

type gitCredentialsDataSource struct {
	dsBase
}

func newGitCredentialsDataSource(providerType string) datasource.DataSource {
	return &gitCredentialsDataSource{dsBase{providerType: providerType, suffix: "_git_credentials"}}
}

type gitCredentialsListModel struct {
	ID    types.String         `tfsdk:"id"`
	Items []gitCredentialModel `tfsdk:"git_credentials"`
}

type gitCredentialModel struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	Provider       types.String `tfsdk:"provider"`
	InstallationID types.String `tfsdk:"installation_id"`
}

func gitCredentialsFromAPI(in []lyngbak.GitCredential) []gitCredentialModel {
	out := make([]gitCredentialModel, 0, len(in))
	for _, c := range in {
		out = append(out, gitCredentialModel{ID: types.StringValue(c.UUID), Name: types.StringValue(c.Name), Provider: types.StringValue(c.Provider), InstallationID: types.StringValue(c.InstallationID)})
	}
	return out
}

func (d *gitCredentialsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists the git credentials of the workspace.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "Data source identifier, equal to the data source type name."},
			"git_credentials": schema.ListNestedAttribute{
				Computed:            true,
				MarkdownDescription: "Git credentials.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":              schema.StringAttribute{Computed: true, MarkdownDescription: "Git credential UUID."},
					"name":            schema.StringAttribute{Computed: true, MarkdownDescription: "Credential name."},
					"provider":        schema.StringAttribute{Computed: true, MarkdownDescription: "Git provider."},
					"installation_id": schema.StringAttribute{Computed: true, MarkdownDescription: "Provider installation ID."},
				}},
			},
		},
	}
}

func (d *gitCredentialsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	items, err := d.client.GitCredentials.List(ctx)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to list git credentials", err)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &gitCredentialsListModel{ID: types.StringValue(d.providerType + d.suffix), Items: gitCredentialsFromAPI(items)})...)
}
