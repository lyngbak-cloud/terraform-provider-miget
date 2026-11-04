package provider

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

func TestVPNGatewaySchema(t *testing.T) {
	ctx := context.Background()
	s := vpnGatewaySchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"client_id", "kind", "organization", "vpc_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	writeOnly := writeOnlyReplaceAttrs(s)
	for _, n := range []string{"client_secret", "auth_key"} {
		a, ok := s.Attributes[n].(schema.StringAttribute)
		if !ok || !a.Sensitive || !a.Optional || a.Computed || !writeOnly[n] {
			t.Errorf("%s must be an optional Sensitive string with the write-only RequiresReplaceIf", n)
		}
	}
	require(t, len(writeOnly) == 2)
	require(t, s.Attributes["client_id"].(schema.StringAttribute).Sensitive)
	for _, n := range []string{"status", "endpoint", "public_ip"} {
		a := s.Attributes[n].(schema.StringAttribute)
		require(t, a.Computed && !a.Optional)
	}
	port := s.Attributes["external_port"].(schema.Int64Attribute)
	require(t, port.Computed && !port.Optional)
}

func TestVPNUserSchema(t *testing.T) {
	ctx := context.Background()
	s := vpnUserSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"name", "vpc_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	for _, n := range []string{"status", "allocated_v4", "public_key", "config", "config_filename"} {
		a := s.Attributes[n].(schema.StringAttribute)
		require(t, a.Computed && !a.Optional)
	}
	require(t, s.Attributes["config"].(schema.StringAttribute).Sensitive)
}

func TestVPCPeerRouteSchema(t *testing.T) {
	ctx := context.Background()
	s := vpcPeerRouteSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"cidr", "description", "gateway_kind", "vpc_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	require(t, s.Attributes["status"].(schema.StringAttribute).Computed)
}

func TestSiteConnectionSchema(t *testing.T) {
	ctx := context.Background()
	s := siteConnectionSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"name", "vpc_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	tunnels := s.Attributes["tunnels"].(schema.ListNestedAttribute)
	psk := tunnels.NestedObject.Attributes["psk"].(schema.StringAttribute)
	require(t, psk.Required && psk.Sensitive)
	require(t, !tunnels.NestedObject.Attributes["remote_gateway"].(schema.StringAttribute).Sensitive)
	for _, n := range []string{"status", "public_ip", "peer_kind"} {
		a := s.Attributes[n].(schema.StringAttribute)
		require(t, a.Computed && !a.Optional)
	}
}
