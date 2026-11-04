package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

func runMove(t *testing.T, providerType, srcType, srcAddr string, version int64, raw string) resource.MoveStateResponse {
	t.Helper()
	s := schema.Schema{Attributes: map[string]schema.Attribute{
		"id": schema.StringAttribute{Computed: true},
		"n":  schema.Int64Attribute{Optional: true},
	}}
	movers := moveFromTwin(providerType, "_thing", s, 0)
	require(t, len(movers) == 1)
	req := resource.MoveStateRequest{
		SourceRawState:        &tfprotov6.RawState{JSON: []byte(raw)},
		SourceProviderAddress: srcAddr,
		SourceTypeName:        srcType,
		SourceSchemaVersion:   version,
	}
	resp := resource.MoveStateResponse{TargetState: tfsdk.State{Schema: s}}
	movers[0].StateMover(context.Background(), req, &resp)
	return resp
}

func TestMoveFromTwin(t *testing.T) {
	raw := `{"id":"x","n":3}`
	check := func(resp resource.MoveStateResponse) {
		t.Helper()
		require(t, !resp.Diagnostics.HasError())
		var id string
		var n int64
		require(t, !resp.TargetState.GetAttribute(context.Background(), path.Root("id"), &id).HasError())
		require(t, !resp.TargetState.GetAttribute(context.Background(), path.Root("n"), &n).HasError())
		require(t, id == "x" && n == 3)
	}
	check(runMove(t, "lyngbak", "miget_thing", "registry.terraform.io/lyngbak-cloud/miget", 0, raw))
	check(runMove(t, "miget", "lyngbak_thing", "registry.terraform.io/lyngbak-cloud/lyngbak", 0, raw))
	check(runMove(t, "lyngbak", "miget_thing", "registry.terraform.io/hashicorp/miget", 0, raw))
	check(runMove(t, "lyngbak", "miget_thing", "registry.terraform.io/lyngbak-cloud/miget", 0, `{"id":"x","n":3,"gone":1}`))

	resp := runMove(t, "lyngbak", "miget_other", "registry.terraform.io/lyngbak-cloud/miget", 0, raw)
	require(t, !resp.Diagnostics.HasError() && resp.TargetState.Raw.IsNull())

	resp = runMove(t, "lyngbak", "miget_thing", "registry.terraform.io/lyngbak-cloud/miget", 1, raw)
	require(t, resp.Diagnostics.HasError())
}
