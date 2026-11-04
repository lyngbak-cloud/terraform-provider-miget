package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var credentialAttrs = []string{"replication_password", "ca_crt", "tls_crt", "tls_key", "s3_access_key", "s3_secret_key"}

func writeOnlyReplaceAttrs(s schema.Schema) map[string]bool {
	ctx := context.Background()
	out := map[string]bool{}
	for name, a := range s.Attributes {
		var descs []string
		switch v := a.(type) {
		case schema.StringAttribute:
			for _, m := range v.PlanModifiers {
				descs = append(descs, m.Description(ctx))
			}
		case schema.Int64Attribute:
			for _, m := range v.PlanModifiers {
				descs = append(descs, m.Description(ctx))
			}
		case schema.BoolAttribute:
			for _, m := range v.PlanModifiers {
				descs = append(descs, m.Description(ctx))
			}
		}
		for _, d := range descs {
			if d == writeOnlyReplaceDesc {
				out[name] = true
			}
		}
	}
	return out
}

func checkDataStoreSchema(t *testing.T, s schema.Schema) {
	t.Helper()
	ctx := context.Background()
	if diags := s.ValidateImplementation(ctx); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	replace := map[string]bool{}
	for _, n := range replaceAttrs(t, s) {
		replace[n] = true
	}
	writeOnly := writeOnlyReplaceAttrs(s)
	for _, n := range credentialAttrs {
		a, ok := s.Attributes[n].(schema.StringAttribute)
		if !ok || !a.Sensitive || !writeOnly[n] {
			t.Errorf("%s must be a Sensitive string with the write-only RequiresReplaceIf", n)
		}
	}
	if len(writeOnly) != len(externalReplicaAttrs) {
		t.Errorf("write-only replace attributes = %v, want %v", writeOnly, externalReplicaAttrs)
	}
	for _, n := range externalReplicaAttrs {
		if !writeOnly[n] || replace[n] {
			t.Errorf("%s must use the write-only RequiresReplaceIf only", n)
		}
	}
	cd, ok := s.Attributes["connection_details"].(schema.MapAttribute)
	require(t, ok && cd.Sensitive && cd.Computed && !cd.Optional)
	wantFloat := float64planmodifier.RequiresReplace().Description(ctx)
	for _, n := range []string{"ram_size", "disk_size", "cpu_size"} {
		a, ok := s.Attributes[n].(schema.Float64Attribute)
		require(t, ok && a.Optional && a.Computed)
		for _, m := range a.PlanModifiers {
			if m.Description(ctx) == wantFloat {
				t.Errorf("%s must not require replacement", n)
			}
		}
	}
	for _, n := range []string{"label", "public_access", "backup_enabled", "scheduled_backup", "instances"} {
		require(t, !replace[n])
	}
	for _, n := range []string{"postgres_version", "storage_access", "creation_mode"} {
		if !replace[n] {
			t.Errorf("%s must require replacement", n)
		}
	}
}

func TestAddonSchema(t *testing.T) {
	s := appAddonSchema()
	checkDataStoreSchema(t, s)
	replace := strings.Join(replaceAttrs(t, s), ",")
	for _, n := range []string{"app_id", "type", "mysql_version", "valkey_version", "sub_path"} {
		require(t, strings.Contains(","+replace+",", ","+n+","))
	}
	require(t, !strings.Contains(","+replace+",", ",label,"))
	require(t, !strings.Contains(","+replace+",", ",mount_point,"))
	sid, ok := s.Attributes["service_id"].(schema.Int64Attribute)
	require(t, ok && sid.Optional && sid.Computed)
	resp := &resource.ImportStateResponse{}
	newAppAddonResource("lyngbak").(resource.ResourceWithImportState).ImportState(context.Background(), resource.ImportStateRequest{ID: "a"}, resp)
	require(t, resp.Diagnostics.HasError())
}

func TestServiceSchema(t *testing.T) {
	s := serviceSchema()
	checkDataStoreSchema(t, s)
	replace := "," + strings.Join(replaceAttrs(t, s), ",") + ","
	for _, n := range []string{"service_type", "resource_id", "mount_point"} {
		require(t, strings.Contains(replace, ","+n+","))
	}
	require(t, !strings.Contains(replace, ",project_id,"))
	env, ok := s.Attributes["environment_variables"].(schema.BoolAttribute)
	require(t, ok && env.Optional && !env.Computed && len(env.PlanModifiers) == 0)
}

func TestServiceMountSchema(t *testing.T) {
	s := serviceMountSchema()
	if diags := s.ValidateImplementation(context.Background()); diags.HasError() {
		t.Fatal(diags)
	}
	checkResourceDescriptions(t, "", s.Attributes)
	want := []string{"app_id", "label", "mount_point", "service_id", "sub_path"}
	if got := replaceAttrs(t, s); !reflect.DeepEqual(got, want) {
		t.Fatalf("RequiresReplace attributes = %v, want %v", got, want)
	}
	resp := &resource.ImportStateResponse{}
	newServiceMountResource("lyngbak").(resource.ResourceWithImportState).ImportState(context.Background(), resource.ImportStateRequest{ID: "a"}, resp)
	require(t, resp.Diagnostics.HasError())
}

func dataStoreTestConfig(t *testing.T, s schema.Schema, values map[string]tftypes.Value) tfsdk.Config {
	t.Helper()
	return tfsdk.Config{Schema: s, Raw: dataStoreObject(s, values)}
}

func dataStoreObject(s schema.Schema, values map[string]tftypes.Value) tftypes.Value {
	typ := s.Type().TerraformType(context.Background()).(tftypes.Object)
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		if v, ok := values[name]; ok {
			vals[name] = v
			continue
		}
		vals[name] = tftypes.NewValue(at, nil)
	}
	return tftypes.NewValue(typ, vals)
}

func dsStr(v string) tftypes.Value  { return tftypes.NewValue(tftypes.String, v) }
func dsNum(v float64) tftypes.Value { return tftypes.NewValue(tftypes.Number, v) }
func dsBool(v bool) tftypes.Value   { return tftypes.NewValue(tftypes.Bool, v) }

func dataStoreErrors(t *testing.T, r resource.ResourceWithValidateConfig, s schema.Schema, values map[string]tftypes.Value) []string {
	t.Helper()
	resp := &resource.ValidateConfigResponse{}
	r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{Config: dataStoreTestConfig(t, s, values)}, resp)
	var out []string
	for _, d := range resp.Diagnostics.Errors() {
		out = append(out, d.Detail())
	}
	return out
}

func TestAddonValidateConfig(t *testing.T) {
	s := appAddonSchema()
	r := newAppAddonResource("lyngbak").(resource.ResourceWithValidateConfig)
	ok := map[string]tftypes.Value{"type": dsStr("postgres"), "postgres_version": dsStr("16"), "backup_enabled": dsBool(true), "instances": dsNum(1), "label": dsStr("l"), "app_id": dsStr("a")}
	require(t, len(dataStoreErrors(t, r, s, ok)) == 0)
	cases := []struct {
		values map[string]tftypes.Value
		want   string
	}{
		{map[string]tftypes.Value{"type": dsStr("mysql"), "backup_enabled": dsBool(true)}, "backup_enabled"},
		{map[string]tftypes.Value{"type": dsStr("storage"), "service_id": dsNum(7), "storage_access": dsStr("RWX")}, "storage_access"},
		{map[string]tftypes.Value{"type": dsStr("valkey"), "postgres_version": dsStr("16")}, "postgres_version"},
		{map[string]tftypes.Value{"type": dsStr("storage"), "ram_size": dsNum(128)}, "ram_size"},
		{map[string]tftypes.Value{"type": dsStr("storage"), "public_access": dsBool(true)}, "public_access"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "mount_point": dsStr("/data")}, "mount_point"},
		{map[string]tftypes.Value{"type": dsStr("mysql"), "creation_mode": dsStr("external_replica")}, "creation_mode"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "external_host": dsStr("h")}, "external_host"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "creation_mode": dsStr("external_replica")}, "external_host"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "creation_mode": dsStr("external_replica"), "external_host": dsStr("h"), "external_port": dsNum(5432)}, "replication_password"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "creation_mode": dsStr("external_replica"), "external_host": dsStr("h"), "external_port": dsNum(5432), "auth_type": dsStr("tls")}, "tls_key"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "creation_mode": dsStr("external_replica"), "external_host": dsStr("h"), "external_port": dsNum(5432), "replication_username": dsStr("u"), "replication_password": dsStr("p"), "public_access": dsBool(false)}, "public_access"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "creation_mode": dsStr("external_replica"), "external_host": dsStr("h"), "external_port": dsNum(5432), "replication_username": dsStr("u"), "replication_password": dsStr("p"), "s3_enabled": dsBool(true)}, "s3_bucket"},
		{map[string]tftypes.Value{"type": dsStr("postgres"), "creation_mode": dsStr("external_replica"), "external_host": dsStr("h"), "external_port": dsNum(5432), "replication_username": dsStr("u"), "replication_password": dsStr("p"), "s3_bucket": dsStr("b")}, "s3_bucket"},
	}
	for i, c := range cases {
		errs := strings.Join(dataStoreErrors(t, r, s, c.values), "\n")
		if !strings.Contains(errs, c.want) {
			t.Errorf("case %d: errors %q do not mention %s", i, errs, c.want)
		}
	}
	replica := map[string]tftypes.Value{"type": dsStr("postgres"), "creation_mode": dsStr("external_replica"), "external_host": dsStr("h"), "external_port": dsNum(5432), "replication_username": dsStr("u"), "replication_password": dsStr("p")}
	require(t, len(dataStoreErrors(t, r, s, replica)) == 0)
	unknown := map[string]tftypes.Value{"type": tftypes.NewValue(tftypes.String, tftypes.UnknownValue), "backup_enabled": dsBool(true)}
	require(t, len(dataStoreErrors(t, r, s, unknown)) == 0)
}

func TestServiceValidateConfig(t *testing.T) {
	s := serviceSchema()
	r := newServiceResource("lyngbak").(resource.ResourceWithValidateConfig)
	require(t, len(dataStoreErrors(t, r, s, map[string]tftypes.Value{"service_type": dsStr("shared_storage"), "mount_point": dsStr("/data")})) == 0)
	for _, c := range []struct {
		values map[string]tftypes.Value
		want   string
	}{
		{map[string]tftypes.Value{"service_type": dsStr("shared_storage"), "cpu_size": dsNum(0.1)}, "cpu_size"},
		{map[string]tftypes.Value{"service_type": dsStr("shared_storage"), "instances": dsNum(3)}, "instances"},
		{map[string]tftypes.Value{"service_type": dsStr("postgres"), "mount_point": dsStr("/data")}, "mount_point"},
		{map[string]tftypes.Value{"service_type": dsStr("postgres"), "storage_access": dsStr("RWX")}, "storage_access"},
		{map[string]tftypes.Value{"service_type": dsStr("shared_storage")}, "mount_point is required for shared_storage services"},
	} {
		errs := strings.Join(dataStoreErrors(t, r, s, c.values), "\n")
		if !strings.Contains(errs, c.want) {
			t.Errorf("errors %q do not mention %s", errs, c.want)
		}
	}
}

func TestServiceValidateConfigMountPointUnknown(t *testing.T) {
	r := newServiceResource("lyngbak").(resource.ResourceWithValidateConfig)
	unknown := map[string]tftypes.Value{"service_type": dsStr("shared_storage"), "mount_point": tftypes.NewValue(tftypes.String, tftypes.UnknownValue)}
	require(t, len(dataStoreErrors(t, r, serviceSchema(), unknown)) == 0)
	pg := map[string]tftypes.Value{"service_type": dsStr("postgres")}
	require(t, len(dataStoreErrors(t, r, serviceSchema(), pg)) == 0)
}

func TestWriteOnlyReplaceIf(t *testing.T) {
	ctx := context.Background()
	obj := tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
	run := func(state, plan types.String) bool {
		req := planmodifier.StringRequest{
			State: tfsdk.State{Raw: obj}, Plan: tfsdk.Plan{Raw: obj},
			StateValue: state, PlanValue: plan, ConfigValue: plan,
		}
		resp := &planmodifier.StringResponse{PlanValue: plan}
		writeOnlyReplaceString().PlanModifyString(ctx, req, resp)
		return resp.RequiresReplace
	}
	require(t, !run(types.StringNull(), types.StringValue("h")))
	require(t, run(types.StringValue("a"), types.StringValue("b")))
	require(t, !run(types.StringValue("a"), types.StringValue("a")))
	require(t, run(types.StringValue("a"), types.StringNull()))
}

func addonModifyPlan(t *testing.T, state, plan map[string]tftypes.Value) *resource.ModifyPlanResponse {
	t.Helper()
	ctx := context.Background()
	s := appAddonSchema()
	planRaw := dataStoreObject(s, plan)
	req := resource.ModifyPlanRequest{
		State: tfsdk.State{Schema: s, Raw: dataStoreObject(s, state)},
		Plan:  tfsdk.Plan{Schema: s, Raw: planRaw},
	}
	resp := &resource.ModifyPlanResponse{Plan: tfsdk.Plan{Schema: s, Raw: planRaw}}
	newAppAddonResource("lyngbak").(resource.ResourceWithModifyPlan).ModifyPlan(ctx, req, resp)
	return resp
}

func TestAddonModifyPlan(t *testing.T) {
	ctx := context.Background()
	details := tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, map[string]tftypes.Value{"internal.hostname": dsStr("h")})
	unknownBool := tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue)
	connectionDetailsUnknown := func(resp *resource.ModifyPlanResponse) bool {
		var m types.Map
		resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, path.Root("connection_details"), &m)...)
		return m.IsUnknown()
	}
	base := map[string]tftypes.Value{"type": dsStr("postgres"), "public_access": dsBool(false), "connection_details": details}
	with := func(k string, v tftypes.Value) map[string]tftypes.Value {
		out := map[string]tftypes.Value{}
		for a, b := range base {
			out[a] = b
		}
		out[k] = v
		return out
	}
	resp := addonModifyPlan(t, base, base)
	require(t, !resp.Diagnostics.HasError() && !connectionDetailsUnknown(resp))
	resp = addonModifyPlan(t, base, with("public_access", dsBool(true)))
	require(t, !resp.Diagnostics.HasError() && connectionDetailsUnknown(resp))
	resp = addonModifyPlan(t, base, with("public_access", unknownBool))
	require(t, !resp.Diagnostics.HasError() && connectionDetailsUnknown(resp))

	storage := map[string]tftypes.Value{"type": dsStr("storage"), "mount_point": dsStr("/a")}
	resp = addonModifyPlan(t, storage, storage)
	require(t, !resp.Diagnostics.HasError())
	resp = addonModifyPlan(t, storage, map[string]tftypes.Value{"type": dsStr("storage"), "mount_point": dsStr("/b")})
	require(t, resp.Diagnostics.HasError() && strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "terraform taint"))
}

type fakeAddonStates struct {
	mu     sync.Mutex
	states []string
	gets   int
	puts   int
}

func (f *fakeAddonStates) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPut {
		f.puts++
	} else {
		f.gets++
	}
	state := f.states[0]
	if len(f.states) > 1 {
		f.states = f.states[1:]
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/services/") {
		fmt.Fprintf(w, `{"uuid":"s1","service_type":"postgres","label":"l","state":%q,"cpu_size":0.1,"resource_id":"r1"}`, state)
		return
	}
	fmt.Fprintf(w, `{"uuid":"a1","type":"postgres","label":"l","state":%q,"cpu_size":0.1}`, state)
}

func fakeStatesClient(t *testing.T, f *fakeAddonStates) *lyngbak.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(srv.Close)
	return lyngbak.New("t", lyngbak.WithBaseURL(srv.URL), lyngbak.WithWorkspaceID("w"))
}

func TestAddonConvergeSkipsWaitWhenNotReady(t *testing.T) {
	f := &fakeAddonStates{states: []string{"stopped"}}
	r := newAppAddonResource("lyngbak").(*appAddonResource)
	r.client = fakeStatesClient(t, f)
	var current, plan appAddonModel
	current.State, current.Label, current.CPUSize = types.StringValue("stopped"), types.StringValue("old"), types.Float64Value(0.1)
	plan.Label, plan.CPUSize = types.StringValue("l"), types.Float64Value(0.1)
	_, diags := r.converge(context.Background(), 2*time.Second, "app1", "a1", plan, current)
	require(t, !diags.HasError() && f.puts == 1 && f.gets == 1)
}

func TestAddonConvergeCrashLoopFails(t *testing.T) {
	f := &fakeAddonStates{states: []string{"healthy", "crashloopbackoff"}}
	r := newAppAddonResource("lyngbak").(*appAddonResource)
	r.client = fakeStatesClient(t, f)
	var current, plan appAddonModel
	current.State, current.Label = types.StringValue("healthy"), types.StringValue("old")
	plan.Label = types.StringValue("l")
	start := time.Now()
	_, diags := r.converge(context.Background(), time.Minute, "app1", "a1", plan, current)
	require(t, diags.HasError() && strings.Contains(diags.Errors()[0].Detail(), "crashloopbackoff"))
	require(t, time.Since(start) < 10*time.Second)
}

func TestServiceConvergeSkipsWaitWhenNotReady(t *testing.T) {
	f := &fakeAddonStates{states: []string{"stopped"}}
	r := newServiceResource("lyngbak").(*serviceResource)
	r.client = fakeStatesClient(t, f)
	var current, plan serviceModel
	current.State, current.Label, current.CPUSize = types.StringValue("stopped"), types.StringValue("old"), types.Float64Value(0.1)
	plan.Label, plan.CPUSize = types.StringValue("l"), types.Float64Value(0.1)
	_, diags := r.converge(context.Background(), 2*time.Second, "s1", plan, current)
	require(t, !diags.HasError() && f.puts == 1 && f.gets == 1)
}
