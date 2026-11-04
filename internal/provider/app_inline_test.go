package provider

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func cron(command, schedule string) cronjobModel {
	return cronjobModel{Command: types.StringValue(command), Schedule: types.StringValue(schedule)}
}

func TestReconcileEnv(t *testing.T) {
	create, update, del := reconcileEnv(map[string]string{"A": "1", "B": "2"}, map[string]string{"A": "1", "B": "3", "C": "4"})
	require(t, reflect.DeepEqual(create, map[string]string{"C": "4"}))
	require(t, reflect.DeepEqual(update, map[string]string{"B": "3"}))
	require(t, len(del) == 0)

	create, update, del = reconcileEnv(map[string]string{"A": "1", "B": "2"}, map[string]string{})
	require(t, len(create) == 0 && len(update) == 0 && reflect.DeepEqual(del, []string{"A", "B"}))

	create, update, del = reconcileEnv(map[string]string{"A": "1"}, nil)
	require(t, len(create) == 0 && len(update) == 0 && len(del) == 0)
}

func TestReconcileSecretFiles(t *testing.T) {
	create, update, del := reconcileSecretFiles(map[string]string{"/a": "x", "/b": "y"}, map[string]string{"/a": "z", "/c": "w"})
	require(t, reflect.DeepEqual(create, map[string]string{"/c": "w"}))
	require(t, reflect.DeepEqual(update, map[string]string{"/a": "z"}))
	require(t, reflect.DeepEqual(del, []string{"/b"}))
}

func TestReconcilePortsToggle(t *testing.T) {
	add, remove, toggle := reconcilePorts([]portModel{newPortModel(8080, "tcp", false)}, []portModel{newPortModel(8080, "tcp", true)})
	require(t, len(add) == 0 && len(remove) == 0)
	require(t, reflect.DeepEqual(toggle, []portModel{newPortModel(8080, "tcp", true)}))

	add, remove, toggle = reconcilePorts(
		[]portModel{newPortModel(5000, "tcp", false), newPortModel(8080, "tcp", false)},
		[]portModel{newPortModel(8080, "tcp", false), newPortModel(8080, "udp", true)},
	)
	require(t, reflect.DeepEqual(add, []portModel{newPortModel(8080, "udp", true)}))
	require(t, reflect.DeepEqual(remove, []portModel{newPortModel(5000, "tcp", false)}))
	require(t, len(toggle) == 0)

	add, remove, toggle = reconcilePorts([]portModel{newPortModel(5000, "tcp", false)}, nil)
	require(t, len(add) == 0 && len(remove) == 0 && len(toggle) == 0)
}

func TestReconcileDomains(t *testing.T) {
	add, remove := reconcileDomains([]string{"a.example.com", "b.example.com"}, []string{"b.example.com", "c.example.com"})
	require(t, reflect.DeepEqual(add, []string{"c.example.com"}))
	require(t, reflect.DeepEqual(remove, []string{"a.example.com"}))

	add, remove = reconcileDomains([]string{"a.example.com"}, nil)
	require(t, len(add) == 0 && len(remove) == 0)
}

func TestReconcileCronjobsScheduleChange(t *testing.T) {
	prior := map[string]cronjobModel{"tick": cron("echo hi", "*/30 * * * *")}

	create, update, del := reconcileCronjobs(prior, map[string]cronjobModel{"tick": cron("echo hi", "*/15 * * * *")})
	require(t, reflect.DeepEqual(create, map[string]cronjobModel{"tick": cron("echo hi", "*/15 * * * *")}))
	require(t, len(update) == 0)
	require(t, reflect.DeepEqual(del, []string{"tick"}))

	create, update, del = reconcileCronjobs(prior, map[string]cronjobModel{"tick": cron("echo bye", "*/30 * * * *")})
	require(t, len(create) == 0 && len(del) == 0)
	require(t, reflect.DeepEqual(update, map[string]cronjobModel{"tick": cron("echo bye", "*/30 * * * *")}))

	create, update, del = reconcileCronjobs(prior, map[string]cronjobModel{"tock": cron("echo x", "0 1 * * *")})
	require(t, reflect.DeepEqual(create, map[string]cronjobModel{"tock": cron("echo x", "0 1 * * *")}))
	require(t, len(update) == 0 && reflect.DeepEqual(del, []string{"tick"}))

	create, update, del = reconcileCronjobs(prior, nil)
	require(t, len(create) == 0 && len(update) == 0 && len(del) == 0)
}

func TestSecretFilesReadKeepsContent(t *testing.T) {
	files := []lyngbak.SecretFile{{Name: "secret-file-a", Filename: "a.txt"}, {Name: "secret-file-b", Filename: "b.txt"}}
	content, names := secretFilesFromAPI(map[string]string{"a.txt": "x"}, files)
	require(t, reflect.DeepEqual(content, map[string]string{"a.txt": "x", "b.txt": ""}))
	require(t, reflect.DeepEqual(names, map[string]string{"a.txt": "secret-file-a", "b.txt": "secret-file-b"}))

	create, update, del := reconcileSecretFiles(content, map[string]string{"a.txt": "x", "c.txt": "y"})
	require(t, reflect.DeepEqual(create, map[string]string{"c.txt": "y"}) && len(update) == 0 && reflect.DeepEqual(del, []string{"b.txt"}))
	_, update, _ = reconcileSecretFiles(content, map[string]string{"a.txt": "x", "b.txt": "z"})
	require(t, reflect.DeepEqual(update, map[string]string{"b.txt": "z"}))

	content, names = secretFilesFromAPI(map[string]string{"a.txt": "x"}, nil)
	require(t, content != nil && len(content) == 0 && len(names) == 0)
}

func TestInlineIDsPlanning(t *testing.T) {
	domains := func(names ...string) types.Set {
		var elems []attr.Value
		for _, n := range names {
			elems = append(elems, types.StringValue(n))
		}
		return types.SetValueMust(types.StringType, elems)
	}
	ids := mapFromStrings(map[string]string{"a.example.com": "u1"})
	state := appModel{Label: types.StringValue("old"), Domains: domains("a.example.com"), DomainIDs: ids}
	plan := appModel{Label: types.StringValue("new"), Domains: domains("a.example.com"), DomainIDs: types.MapUnknown(types.StringType)}
	got := modifyAppPlan(t, plan, plan, state)
	require(t, got.DomainIDs.Equal(ids))

	plan.Domains = domains("a.example.com", "b.example.com")
	got = modifyAppPlan(t, plan, plan, state)
	require(t, got.DomainIDs.IsUnknown())

	plan.Domains = types.SetNull(types.StringType)
	got = modifyAppPlan(t, plan, plan, state)
	require(t, got.DomainIDs.IsNull())
}

func TestDomainDetailsFromAPI(t *testing.T) {
	got := domainDetailsFromAPI([]lyngbak.Domain{
		{UUID: "u1", Name: "a.example.com", DNSTarget: "t.example.net", VerificationStatus: "verified"},
		{UUID: "u2", Name: "b.example.com", VerificationStatus: "pending", VerificationToken: "tok"},
	})
	var out map[string]domainDetailModel
	require(t, !got.ElementsAs(context.Background(), &out, false).HasError())
	require(t, len(out) == 2)
	require(t, out["a.example.com"].ID.ValueString() == "u1" && out["a.example.com"].DNSTarget.ValueString() == "t.example.net")
	require(t, out["a.example.com"].VerificationStatus.ValueString() == "verified" && out["a.example.com"].VerificationToken.ValueString() == "")
	require(t, out["b.example.com"].ID.ValueString() == "u2" && out["b.example.com"].VerificationToken.ValueString() == "tok")
	require(t, domainDetailsFromAPI(nil).ElementType(context.Background()) != nil && len(domainDetailsFromAPI(nil).Elements()) == 0)
}

func TestDomainDetailsPlanning(t *testing.T) {
	domains := func(names ...string) types.Set {
		var elems []attr.Value
		for _, n := range names {
			elems = append(elems, types.StringValue(n))
		}
		return types.SetValueMust(types.StringType, elems)
	}
	details := domainDetailsFromAPI([]lyngbak.Domain{{UUID: "u1", Name: "a.example.com", VerificationStatus: "pending"}})
	unknown := types.MapUnknown(types.ObjectType{AttrTypes: domainDetailAttrTypes})
	state := appModel{Label: types.StringValue("old"), Domains: domains("a.example.com"), DomainDetails: details}
	plan := appModel{Label: types.StringValue("new"), Domains: domains("a.example.com"), DomainDetails: unknown}
	got := modifyAppPlan(t, plan, plan, state)
	require(t, got.DomainDetails.IsUnknown())

	plan.Domains = domains("a.example.com", "b.example.com")
	got = modifyAppPlan(t, plan, plan, state)
	require(t, got.DomainDetails.IsUnknown())

	plan.Domains = types.SetNull(types.StringType)
	got = modifyAppPlan(t, plan, plan, state)
	require(t, got.DomainDetails.IsNull())

	m := appModel{DomainDetails: unknown}
	nullUnknownInlineIDs(&m)
	require(t, m.DomainDetails.IsNull())
}

func TestPortsSkipFixedPort(t *testing.T) {
	out, ids := portsFromAPI([]lyngbak.Port{
		{ID: 1, InternalPort: 5000, Protocol: "tcp"},
		{ID: 2, InternalPort: 5000, Protocol: "udp", Public: true},
		{ID: 3, InternalPort: 8080, Protocol: "tcp"},
	})
	require(t, reflect.DeepEqual(out, []portModel{newPortModel(8080, "tcp", false)}))
	require(t, reflect.DeepEqual(ids, map[string]string{"8080/tcp": "3"}))

	validate := func(ports ...portModel) bool {
		s := appSchema()
		req := resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: appTFValue(t, appModel{Ports: portsToSet(ports)})}}
		var resp resource.ValidateConfigResponse
		(&appResource{}).ValidateConfig(context.Background(), req, &resp)
		return !resp.Diagnostics.HasError()
	}
	require(t, validate(newPortModel(5001, "udp", false), newPortModel(8080, "tcp", true)))
	require(t, !validate(newPortModel(5000, "tcp", false)))
	require(t, !validate(newPortModel(5000, "udp", false)))
	require(t, !validate(newPortModel(8080, "tcp", false), newPortModel(8080, "tcp", true)))
}

func TestPlatformVarKeysExcluded(t *testing.T) {
	addons := []lyngbak.Addon{
		{Var: map[string]any{"key": "PG_ABC_URL", "value": "postgres://u:p@pg:5432/db"}},
		{ConnectionDetails: map[string]any{"internal": map[string]any{"connection_url": "redis://:p@vk:6379/0"}}},
		{Type: "storage"},
	}
	keys, urls := addonVarSources(addons)
	vars := []lyngbak.Variable{
		{Key: "PG_ABC_URL", Value: "postgres://u:p@pg:5432/db"},
		{Key: "DATABASE_URL", Value: "postgres://u:p@pg:5432/db"},
		{Key: "REDIS_URL", Value: "redis://:p@vk:6379/0"},
		{Key: "DB_COPY", Value: "postgres://u:p@pg:5432/db"},
		{Key: "A", Value: "1"},
	}
	require(t, reflect.DeepEqual(platformVarKeys(vars, keys, urls), map[string]bool{"PG_ABC_URL": true, "DATABASE_URL": true, "REDIS_URL": true}))

	own := []lyngbak.Variable{{Key: "DATABASE_URL", Value: "postgres://mine"}}
	require(t, len(platformVarKeys(own, keys, urls)) == 0)

	services := []lyngbak.Service{
		{Name: "postgres-service-ab1cd", ProjectID: "p1", ServiceType: "postgres"},
		{Name: "shared-storage-x", ProjectID: "p1", ServiceType: "shared_storage"},
		{Name: "postgres-service-other", ProjectID: "p2", ServiceType: "postgres"},
	}
	projectKeys := serviceVarKeys(services, "p1")
	require(t, reflect.DeepEqual(projectKeys, map[string]bool{"POSTGRES_SERVICE_AB1CD_URL": true}))
	projectVars := []lyngbak.Variable{
		{Key: "POSTGRES_SERVICE_AB1CD_URL", Value: "postgres://s"},
		{Key: "DATABASE_URL", Value: "postgres://s"},
		{Key: "B", Value: "2"},
	}
	require(t, reflect.DeepEqual(platformVarKeys(projectVars, projectKeys, nil), map[string]bool{"POSTGRES_SERVICE_AB1CD_URL": true, "DATABASE_URL": true}))
}

func TestDomainPairsMissing(t *testing.T) {
	require(t, len(domainPairsMissing([]string{"a.tfacc.example.com", "x.example", "www.x.example", "*.y.example"})) == 0)
	require(t, reflect.DeepEqual(domainPairsMissing([]string{"x.example", "www.z.example.com"}), []string{"www.x.example", "z.example.com"}))
}
