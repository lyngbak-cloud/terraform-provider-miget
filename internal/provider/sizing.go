package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

const forcedFreeCPU = 0.1

func keepIfForced(prior, api types.Float64, forced float64, freePlan bool) types.Float64 {
	if freePlan && !api.IsNull() && !api.IsUnknown() && api.ValueFloat64() == forced && float64Changed(prior, api) {
		return prior
	}
	return api
}

func keepBackupIfFree(prior types.Bool, api *bool, freePlan bool) types.Bool {
	if api == nil {
		return types.BoolNull()
	}
	if freePlan && !*api && !prior.IsNull() && !prior.IsUnknown() && prior.ValueBool() {
		return prior
	}
	return types.BoolValue(*api)
}

func isFreePlan(ctx context.Context, c *lyngbak.Client, resourceID string) (bool, error) {
	res, err := c.Resources.Get(ctx, resourceID)
	if err != nil {
		return false, err
	}
	return res.Plan.UnitPrice == 0, nil
}

func normalizeFreePlan(ctx context.Context, c *lyngbak.Client, resourceID func(context.Context) (string, error), priorCPU types.Float64, apiCPU float64, priorBackup types.Bool, apiBackup *bool) (types.Float64, types.Bool, error) {
	cpu := types.Float64Value(apiCPU)
	cpuForced := apiCPU == forcedFreeCPU && float64Changed(priorCPU, cpu)
	backupForced := apiBackup != nil && !*apiBackup && !priorBackup.IsNull() && !priorBackup.IsUnknown() && priorBackup.ValueBool()
	free := false
	if cpuForced || backupForced {
		id, err := resourceID(ctx)
		if err != nil {
			return cpu, types.BoolNull(), err
		}
		if free, err = isFreePlan(ctx, c, id); err != nil {
			return cpu, types.BoolNull(), err
		}
	}
	return keepIfForced(priorCPU, cpu, forcedFreeCPU, free), keepBackupIfFree(priorBackup, apiBackup, free), nil
}

func flattenConnectionDetails(in map[string]any) map[string]string {
	out := map[string]string{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch t := v.(type) {
		case nil:
		case map[string]any:
			for k, x := range t {
				key := k
				if prefix != "" {
					key = prefix + "." + k
				}
				walk(key, x)
			}
		default:
			out[prefix] = fmt.Sprint(t)
		}
	}
	walk("", in)
	return out
}

func dataStoreReady(kind, id, state string) (bool, error) {
	switch state {
	case "running", "healthy", "bound", "active":
		return true, nil
	case "failed", "crashloopbackoff", "failing", "lost":
		return false, fmt.Errorf("%s %s entered state %q", kind, id, state)
	}
	return false, nil
}

func boolString(v types.Bool) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	if v.ValueBool() {
		return "true"
	}
	return "false"
}
