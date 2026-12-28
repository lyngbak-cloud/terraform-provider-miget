package provider

import (
	"context"
	"net/http"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

const defaultAPIURL = "https://app.miget.com/api/v1"

type migetProvider struct {
	version      string
	providerType string
}

type providerModel struct {
	APIToken    types.String `tfsdk:"api_token"`
	WorkspaceID types.String `tfsdk:"workspace_id"`
	APIURL      types.String `tfsdk:"api_url"`
}

type providerData struct {
	client *lyngbak.Client
}

func New(version, providerType string) func() provider.Provider {
	return func() provider.Provider {
		return &migetProvider{version: version, providerType: providerType}
	}
}

func (p *migetProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = p.providerType
	resp.Version = p.version
}

func (p *migetProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage Miget PaaS resources.",
		Attributes: map[string]schema.Attribute{
			"api_token": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				MarkdownDescription: "Miget API token. Can also be set with the `MIGET_API_TOKEN` environment variable.",
			},
			"workspace_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Workspace ID. Can also be set with the `MIGET_WORKSPACE_ID` environment variable.",
			},
			"api_url": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Miget API base URL. Can also be set with the `MIGET_API_URL` environment variable. Defaults to `" + defaultAPIURL + "`.",
			},
		},
	}
}

func resolveConfig(cfg providerModel, getenv func(string) string) (token, workspace, apiURL string, diags diag.Diagnostics) {
	pick := func(v types.String, env string) string {
		if !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
			return v.ValueString()
		}
		return getenv(env)
	}
	token = pick(cfg.APIToken, "MIGET_API_TOKEN")
	workspace = pick(cfg.WorkspaceID, "MIGET_WORKSPACE_ID")
	apiURL = pick(cfg.APIURL, "MIGET_API_URL")
	if apiURL == "" {
		apiURL = defaultAPIURL
	}
	if token == "" {
		diags.AddAttributeError(path.Root("api_token"), "Missing API token",
			"Set the api_token provider attribute or the MIGET_API_TOKEN environment variable.")
	}
	return token, workspace, apiURL, diags
}

func (p *migetProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	token, workspace, apiURL, diags := resolveConfig(cfg, getenv)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	client := lyngbak.New(token,
		lyngbak.WithBaseURL(apiURL),
		lyngbak.WithWorkspaceID(workspace),
		lyngbak.WithHTTPClient(&http.Client{Transport: newTransport(http.DefaultTransport)}),
		lyngbak.WithUserAgent("terraform-provider-"+p.providerType+"/"+p.version),
	)
	data := &providerData{client: client}
	resp.ResourceData = data
	resp.DataSourceData = data
}

func (p *migetProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return newResourceResource(p.providerType) },
		func() resource.Resource { return newProjectResource(p.providerType) },
		func() resource.Resource { return newProjectEnvVarResource(p.providerType) },
		func() resource.Resource { return newProjectSecretFileResource(p.providerType) },
		func() resource.Resource { return newProjectResourceAssignmentResource(p.providerType) },
		func() resource.Resource { return newSSHKeyResource(p.providerType) },
		func() resource.Resource { return newContainerRegistryCredentialResource(p.providerType) },
		func() resource.Resource { return newAppResource(p.providerType) },
		func() resource.Resource { return newAppEnvVarResource(p.providerType) },
		func() resource.Resource { return newAppSecretFileResource(p.providerType) },
		func() resource.Resource { return newAppDomainResource(p.providerType) },
		func() resource.Resource { return newAppPortResource(p.providerType) },
		func() resource.Resource { return newAppCronjobResource(p.providerType) },
		func() resource.Resource { return newAppAddonResource(p.providerType) },
		func() resource.Resource { return newServiceResource(p.providerType) },
		func() resource.Resource { return newServiceMountResource(p.providerType) },
		func() resource.Resource { return newBucketResource(p.providerType) },
		func() resource.Resource { return newVPCResource(p.providerType) },
		func() resource.Resource { return newVPCSubnetResource(p.providerType) },
		func() resource.Resource { return newVPCAttachmentResource(p.providerType) },
		func() resource.Resource { return newVPNGatewayResource(p.providerType) },
		func() resource.Resource { return newVPNUserResource(p.providerType) },
		func() resource.Resource { return newVPCPeerRouteResource(p.providerType) },
		func() resource.Resource { return newSiteConnectionResource(p.providerType) },
		func() resource.Resource { return newStaticSiteResource(p.providerType) },
		func() resource.Resource { return newStaticSiteDomainResource(p.providerType) },
		func() resource.Resource { return newStackResource(p.providerType) },
		func() resource.Resource { return newWebhookResource(p.providerType) },
		func() resource.Resource { return newLogReceiverResource(p.providerType) },
		func() resource.Resource { return newLogStorageResource(p.providerType) },
		func() resource.Resource { return newAppPreviewEnvironmentsResource(p.providerType) },
		func() resource.Resource { return newProjectRestrictionResource(p.providerType) },
	}
}

func (p *migetProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		func() datasource.DataSource { return newRegionsDataSource(p.providerType) },
		func() datasource.DataSource { return newPlansDataSource(p.providerType) },
		func() datasource.DataSource { return newComponentsDataSource(p.providerType) },
		func() datasource.DataSource { return newGitCredentialsDataSource(p.providerType) },
		func() datasource.DataSource { return newResourceDataSource(p.providerType) },
		func() datasource.DataSource { return newProjectDataSource(p.providerType) },
		func() datasource.DataSource { return newAppDataSource(p.providerType) },
		func() datasource.DataSource { return newVPCDataSource(p.providerType) },
	}
}

func getenv(k string) string {
	return os.Getenv(k)
}
