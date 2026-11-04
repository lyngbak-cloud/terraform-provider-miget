package provider

import (
	"context"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

func TestVPCAttachmentSchema(t *testing.T) {
	ctx := context.Background()
	s := vpcAttachmentSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	require(t, s.Blocks["timeouts"] != nil)
	got := replacedAttributes(s)
	want := []string{"attachable_id", "attachable_type", "static_ip", "subnet_id", "vpc_id"}
	if !slices.Equal(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	static := s.Attributes["static_ip"].(schema.BoolAttribute)
	require(t, static.Optional && static.Computed && static.Default != nil)
	for _, name := range []string{"address_v4", "address_v6"} {
		a := s.Attributes[name].(schema.StringAttribute)
		require(t, a.Computed && !a.Optional && len(a.PlanModifiers) == 1)
	}
}
