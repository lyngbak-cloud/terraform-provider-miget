package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
)

func TestProjectSchema(t *testing.T) {
	ctx := context.Background()
	s := projectSchema()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	desc, ok := s.Attributes["description"].(schema.StringAttribute)
	if !ok {
		t.Fatal("description is not a string attribute")
	}
	require(t, desc.Default != nil)
	require(t, desc.Optional && desc.Computed)
	require(t, s.Attributes["name"].IsRequired())
	require(t, s.Attributes["id"].IsComputed())
}
