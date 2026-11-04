package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func require(t *testing.T, ok bool) {
	t.Helper()
	if !ok {
		t.Fatal("requirement failed")
	}
}

func TestResolveConfig(t *testing.T) {
	env := map[string]string{"MIGET_API_TOKEN": "envtok", "MIGET_WORKSPACE_ID": "envws", "MIGET_API_URL": "https://x.example/api/v1"}
	get := func(k string) string { return env[k] }
	tok, ws, u, d := resolveConfig(providerModel{}, get)
	require(t, !d.HasError() && tok == "envtok" && ws == "envws" && u == "https://x.example/api/v1")
	tok, _, u, _ = resolveConfig(providerModel{APIToken: types.StringValue("cfgtok"), APIURL: types.StringValue("https://y.example/api/v1")}, get)
	require(t, tok == "cfgtok" && u == "https://y.example/api/v1")
	_, _, u, _ = resolveConfig(providerModel{APIToken: types.StringValue("t")}, func(string) string { return "" })
	require(t, u == "https://app.miget.com/api/v1")
	_, _, _, d = resolveConfig(providerModel{}, func(string) string { return "" })
	require(t, d.HasError())
}

func TestProviderTypeName(t *testing.T) {
	for _, name := range []string{"lyngbak", "miget"} {
		var resp provider.MetadataResponse
		New("x", name)().Metadata(context.Background(), provider.MetadataRequest{}, &resp)
		require(t, resp.TypeName == name)
	}
}

func TestProviderSchemaTokenSensitive(t *testing.T) {
	var resp provider.SchemaResponse
	New("x", "lyngbak")().Schema(context.Background(), provider.SchemaRequest{}, &resp)
	attr, ok := resp.Schema.Attributes["api_token"]
	require(t, ok && attr.IsSensitive() && attr.IsOptional())
}

func TestProviderResourcesPrefixed(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"lyngbak", "miget"} {
		p := New("x", name)()
		for _, f := range p.Resources(ctx) {
			var resp resource.MetadataResponse
			f().Metadata(ctx, resource.MetadataRequest{ProviderTypeName: name}, &resp)
			require(t, strings.HasPrefix(resp.TypeName, name+"_"))
		}
		for _, f := range p.DataSources(ctx) {
			var resp datasource.MetadataResponse
			f().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: name}, &resp)
			require(t, strings.HasPrefix(resp.TypeName, name+"_"))
		}
	}
}
