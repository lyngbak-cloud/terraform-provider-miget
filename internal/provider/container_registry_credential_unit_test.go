package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func registryModel(token string) containerRegistryCredentialModel {
	return containerRegistryCredentialModel{
		ID:               types.StringValue("id"),
		Name:             types.StringValue("n"),
		Registry:         types.StringValue("docker_hub"),
		Username:         types.StringValue("u"),
		Token:            types.StringValue(token),
		RegistryHostname: types.StringValue(""),
		SkipValidation:   types.BoolValue(true),
	}
}

func TestRegistryCredentialUpdateRequest(t *testing.T) {
	same := registryCredentialUpdateRequest(registryModel("a"), registryModel("a"))
	require(t, same.Token == "")
	require(t, same.Name == "n" && same.Username == "u" && same.Registry == "docker_hub")
	require(t, same.SkipValidation != nil && *same.SkipValidation)
	changed := registryCredentialUpdateRequest(registryModel("b"), registryModel("a"))
	require(t, changed.Token == "b")
	afterImport := registryModel("b")
	afterImport.Token = types.StringNull()
	require(t, registryCredentialUpdateRequest(registryModel("b"), afterImport).Token == "b")
}

func TestSSHKeyAndRegistrySchemas(t *testing.T) {
	ctx := context.Background()
	for name, s := range map[string]schema.Schema{"ssh_key": sshKeySchema(), "registry": containerRegistryCredentialSchema()} {
		if diags := s.ValidateImplementation(ctx); diags.HasError() {
			t.Fatalf("%s: %v", name, diags)
		}
		checkResourceDescriptions(t, "", s.Attributes)
	}
	tok, ok := containerRegistryCredentialSchema().Attributes["token"].(schema.StringAttribute)
	require(t, ok && tok.Sensitive)
	host := containerRegistryCredentialSchema().Attributes["registry_hostname"]
	require(t, host.IsOptional() && host.IsComputed())
}

func TestSSHKeyImportRejectsNonNumeric(t *testing.T) {
	r := newSSHKeyResource("lyngbak").(resource.ResourceWithImportState)
	resp := &resource.ImportStateResponse{}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: "abc"}, resp)
	require(t, resp.Diagnostics.HasError())
}

func TestSSHPublicKeySemanticEquals(t *testing.T) {
	ctx := context.Background()
	base := newSSHPublicKeyValue("ssh-ed25519 AAAAkey")
	cases := []struct {
		other string
		want  bool
	}{
		{"ssh-ed25519 AAAAkey", true},
		{"ssh-ed25519 AAAAkey user@host", true},
		{"ssh-ed25519 AAAAkey\n", true},
		{"  ssh-ed25519   AAAAkey  comment words\n", true},
		{"ssh-ed25519 AAAAother", false},
		{"ssh-rsa AAAAkey", false},
	}
	for _, c := range cases {
		got, diags := base.StringSemanticEquals(ctx, newSSHPublicKeyValue(c.other))
		require(t, !diags.HasError())
		if got != c.want {
			t.Fatalf("%q: got %v want %v", c.other, got, c.want)
		}
	}
}

func TestSSHPublicKeyRequiresReplace(t *testing.T) {
	ctx := context.Background()
	m := sshPublicKeyRequiresReplace()
	cases := []struct {
		plan string
		want bool
	}{
		{"ssh-ed25519 AAAAkey new-comment\n", false},
		{"ssh-ed25519 AAAAkey", false},
		{"ssh-ed25519 AAAAother", true},
	}
	for _, c := range cases {
		req := planmodifier.StringRequest{
			Plan:       tfsdk.Plan{Raw: tftypes.NewValue(tftypes.String, c.plan)},
			State:      tfsdk.State{Raw: tftypes.NewValue(tftypes.String, "ssh-ed25519 AAAAkey old")},
			PlanValue:  types.StringValue(c.plan),
			StateValue: types.StringValue("ssh-ed25519 AAAAkey old"),
		}
		resp := &planmodifier.StringResponse{}
		m.PlanModifyString(ctx, req, resp)
		if resp.RequiresReplace != c.want {
			t.Fatalf("%q: got %v want %v", c.plan, resp.RequiresReplace, c.want)
		}
	}
}
