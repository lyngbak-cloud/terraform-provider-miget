package provider

import (
	"context"
	"fmt"
	pathpkg "path"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func moveFromTwin(providerType, suffix string, s schema.Schema, version int64) []resource.StateMover {
	twin := "miget"
	if providerType == "miget" {
		twin = "lyngbak"
	}
	return []resource.StateMover{{
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if req.SourceTypeName != twin+suffix || pathpkg.Base(req.SourceProviderAddress) != twin {
				return
			}
			if req.SourceSchemaVersion != version {
				resp.Diagnostics.AddError("Unsupported source schema version", fmt.Sprintf("expected schema version %d, got %d", version, req.SourceSchemaVersion))
				return
			}
			val, err := req.SourceRawState.UnmarshalWithOpts(s.Type().TerraformType(ctx), tfprotov6.UnmarshalOpts{
				ValueFromJSONOpts: tftypes.ValueFromJSONOpts{IgnoreUndefinedAttributes: true},
			})
			if err != nil {
				resp.Diagnostics.AddError("Unable to read source state", err.Error())
				return
			}
			resp.TargetState.Raw = val
			resp.TargetPrivate = req.SourcePrivate
		},
	}}
}
