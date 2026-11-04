package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestKeepIfForced(t *testing.T) {
	prior := types.Float64Value(0.5)
	forced := types.Float64Value(0.1)
	require(t, keepIfForced(prior, forced, 0.1, true).Equal(prior))
	require(t, keepIfForced(prior, forced, 0.1, false).Equal(forced))
	require(t, keepIfForced(prior, types.Float64Value(0.5), 0.1, true).Equal(prior))
	require(t, keepIfForced(types.Float64Null(), forced, 0.1, true).Equal(forced))
	require(t, keepIfForced(types.Float64Unknown(), forced, 0.1, true).Equal(forced))
	require(t, keepIfForced(prior, types.Float64Value(0.25), 0.1, true).Equal(types.Float64Value(0.25)))
}

func TestKeepBackupIfFree(t *testing.T) {
	prior := types.BoolValue(true)
	require(t, keepBackupIfFree(prior, lyngbak.Ptr(false), true).Equal(prior))
	require(t, keepBackupIfFree(prior, lyngbak.Ptr(false), false).Equal(types.BoolValue(false)))
	require(t, keepBackupIfFree(types.BoolValue(false), lyngbak.Ptr(true), true).Equal(types.BoolValue(true)))
	require(t, keepBackupIfFree(types.BoolUnknown(), lyngbak.Ptr(false), true).Equal(types.BoolValue(false)))
	require(t, keepBackupIfFree(prior, nil, true).IsNull())
}

func sizingTestClient(t *testing.T, unitPrice string, calls *int) *lyngbak.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"uuid":"res-1","plan":{"code_name":"p","unit_price":` + unitPrice + `}}`))
	}))
	t.Cleanup(srv.Close)
	return lyngbak.New("t", lyngbak.WithBaseURL(srv.URL), lyngbak.WithWorkspaceID("w"))
}

func TestIsFreePlan(t *testing.T) {
	ctx := context.Background()
	var calls int
	free, err := isFreePlan(ctx, sizingTestClient(t, "0", &calls), "res-1")
	require(t, err == nil && free)
	free, err = isFreePlan(ctx, sizingTestClient(t, "500", &calls), "res-1")
	require(t, err == nil && !free)
}

func TestNormalizeFreePlanLooksUpOnlyOnDifference(t *testing.T) {
	ctx := context.Background()
	var calls int
	c := sizingTestClient(t, "0", &calls)
	lookups := 0
	resID := func(context.Context) (string, error) { lookups++; return "res-1", nil }
	cpu, backup, err := normalizeFreePlan(ctx, c, resID, types.Float64Value(0.5), 0.5, types.BoolValue(true), lyngbak.Ptr(true))
	require(t, err == nil && lookups == 0 && calls == 0)
	require(t, cpu.Equal(types.Float64Value(0.5)) && backup.Equal(types.BoolValue(true)))
	cpu, backup, err = normalizeFreePlan(ctx, c, resID, types.Float64Value(0.5), 0.1, types.BoolValue(true), lyngbak.Ptr(false))
	require(t, err == nil && lookups == 1 && calls == 1)
	require(t, cpu.Equal(types.Float64Value(0.5)) && backup.Equal(types.BoolValue(true)))
	cpu, _, err = normalizeFreePlan(ctx, c, resID, types.Float64Value(0.5), 0.25, types.BoolNull(), nil)
	require(t, err == nil && lookups == 1 && cpu.Equal(types.Float64Value(0.25)))
}

func TestFlattenConnectionDetails(t *testing.T) {
	got := flattenConnectionDetails(map[string]any{
		"internal": map[string]any{"hostname": "h", "port": float64(5432), "password": "p", "missing": nil},
		"external": map[string]any{},
		"top":      true,
	})
	want := map[string]string{"internal.hostname": "h", "internal.port": "5432", "internal.password": "p", "top": "true"}
	require(t, len(got) == len(want))
	for k, v := range want {
		require(t, got[k] == v)
	}
	require(t, len(flattenConnectionDetails(nil)) == 0)
}

func TestDataStoreReady(t *testing.T) {
	for _, s := range []string{"running", "healthy", "bound", "active"} {
		ok, err := dataStoreReady("add-on", "x", s)
		require(t, ok && err == nil)
	}
	for _, s := range []string{"pending", "processing", "creating", "stopped", "degraded"} {
		ok, err := dataStoreReady("add-on", "x", s)
		require(t, !ok && err == nil)
	}
	for _, s := range []string{"failed", "crashloopbackoff", "failing", "lost"} {
		_, err := dataStoreReady("add-on", "x", s)
		require(t, err != nil)
	}
}
