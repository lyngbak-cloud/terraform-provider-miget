package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSameRegion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"eu", "eu-east-1", true}, {"eu-east-1", "eu", true}, {"eu", "eu", true}, {"us", "eu-east-1", false}, {"us-east-1", "eu-east-1", false}} {
		if got := sameRegion(c.a, c.b); got != c.want {
			t.Errorf("sameRegion(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestKeepRegion(t *testing.T) {
	if got := keepRegion(types.StringValue("eu-east-1"), "eu"); got.ValueString() != "eu-east-1" {
		t.Errorf("a long code in state should stay, got %q", got.ValueString())
	}
	if got := keepRegion(types.StringValue("eu-east-1"), "us"); got.ValueString() != "us" {
		t.Errorf("another region should replace it, got %q", got.ValueString())
	}
	if got := keepRegion(types.StringUnknown(), "eu"); got.ValueString() != "eu" {
		t.Errorf("an unknown value should take the answer, got %q", got.ValueString())
	}
}
