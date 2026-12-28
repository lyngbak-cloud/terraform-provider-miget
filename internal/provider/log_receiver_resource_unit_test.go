package provider_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

const (
	logReceiverAddr = "lyngbak_log_receiver.t"
	logEndpoint     = "  endpoint = \"https://search.example.test:9200\"\n"
	logTargetApp    = "  target_app_id = \"" + logTargetID + "\"\n  target_port = 9200\n  target_scheme = \"http\"\n"
	logBasic        = "  credentials = {\n    type = \"basic\"\n    username = \"writer-name\"\n    password = \"hunter2-secret\"\n  }\n"
)

func (f *fakeLogAPI) receiver(parts ...string) string {
	return f.provider() + "\nresource \"lyngbak_log_receiver\" \"t\" {\n  name = \"search\"\n  settings = {\n    index = \"logs-{app}\"\n  }\n" + strings.Join(parts, "") + "}\n"
}

func expectAction(addr string, action plancheck.ResourceActionType) resource.ConfigPlanChecks {
	return resource.ConfigPlanChecks{
		PreApply:             []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, action)},
		PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
	}
}

var expectNothing = resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}

func logSteps(t *testing.T, steps ...resource.TestStep) {
	t.Helper()
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProviderFactories, Steps: steps})
}

func (f *fakeLogAPI) checkCells(receiver string, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		for uuid, value := range want {
			if got := f.cell(uuid, receiver); got != value {
				return fmt.Errorf("cell of %s = %q, want %q", uuid, got, value)
			}
		}
		return nil
	}
}

func (f *fakeLogAPI) checkRequests(want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !reflect.DeepEqual(f.requests, want) {
			return fmt.Errorf("requests = %q, want %q", f.requests, want)
		}
		return nil
	}
}

func (f *fakeLogAPI) checkCredentials(uuid string, want map[string]any) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if got := f.receivers[uuid].credentials; !reflect.DeepEqual(got, want) {
			return fmt.Errorf("stored credentials = %v, want %v", got, want)
		}
		return nil
	}
}

func TestUnitLogReceiver_lifecycle(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, logBasic)
	basic := map[string]any{"type": "basic", "username": "writer-name", "password": "hunter2-secret"}
	logSteps(t,
		resource.TestStep{
			Config: cfg,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					acctest.ExpectSensitive(logReceiverAddr, "credentials", "username"),
					acctest.ExpectSensitive(logReceiverAddr, "credentials", "password"),
				},
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(logReceiverAddr, "id", "lr1"),
				resource.TestCheckResourceAttr(logReceiverAddr, "kind", "opensearch"),
				resource.TestCheckResourceAttr(logReceiverAddr, "enabled", "true"),
				resource.TestCheckResourceAttr(logReceiverAddr, "default_on", "true"),
				resource.TestCheckResourceAttr(logReceiverAddr, "sources.#", "6"),
				resource.TestCheckResourceAttr(logReceiverAddr, "settings.mode", "index"),
				resource.TestCheckResourceAttr(logReceiverAddr, "settings.json_field", "json"),
				resource.TestCheckResourceAttr(logReceiverAddr, "credentials.password", "hunter2-secret"),
				f.checkCredentials("lr1", basic),
				f.checkRequests("POST log_receivers"),
				f.checkCells("lr1", map[string]string{"free1": "off automatic", "a1": "inherit"}),
			),
		},
		resource.TestStep{
			PreConfig: f.do(f.clearLog),
			Config: strings.Replace(f.receiver(logEndpoint, logBasic, "  enabled = false\n  default_on = false\n  sources = [\"database\", \"app\"]\n"),
				"{app}\"\n", "{project}\"\n    mode = \"data_stream\"\n    pipeline = \"clean\"\n    parse_json = true\n    json_field = \"fields\"\n", 1),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(logReceiverAddr, "id", "lr1"),
				resource.TestCheckResourceAttr(logReceiverAddr, "enabled", "false"),
				resource.TestCheckResourceAttr(logReceiverAddr, "default_on", "false"),
				resource.TestCheckResourceAttr(logReceiverAddr, "sources.#", "2"),
				resource.TestCheckResourceAttr(logReceiverAddr, "settings.index", "logs-{project}"),
				resource.TestCheckResourceAttr(logReceiverAddr, "settings.pipeline", "clean"),
				resource.TestCheckResourceAttr(logReceiverAddr, "settings.parse_json", "true"),
				f.checkRequests("PATCH log_receivers/lr1"),
			),
		},
		resource.TestStep{
			Config:           cfg,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(logReceiverAddr, "settings.pipeline", ""),
				resource.TestCheckResourceAttr(logReceiverAddr, "enabled", "true"),
				resource.TestCheckResourceAttr(logReceiverAddr, "sources.#", "6"),
			),
		},
	)
	if n := f.count("DELETE log_receivers/lr1"); n != 1 || len(f.receivers) != 0 {
		t.Fatalf("deletes = %d, left = %d", n, len(f.receivers))
	}
}

func TestUnitLogReceiver_destination(t *testing.T) {
	f := newFakeLogAPI(t)
	basic := map[string]any{"type": "basic", "username": "writer-name", "password": "hunter2-secret"}
	step := func(check resource.TestCheckFunc, parts ...string) resource.TestStep {
		return resource.TestStep{
			Config:           f.receiver(append(parts, logBasic)...),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            resource.ComposeAggregateTestCheckFunc(check, f.checkCredentials("lr1", basic)),
		}
	}
	cleared := func(fields ...string) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			for _, field := range fields {
				if v := f.receivers["lr1"].fields[field]; v != nil {
					return fmt.Errorf("%s = %v, want null", field, v)
				}
			}
			return nil
		}
	}
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, logBasic)},
		step(resource.TestCheckResourceAttr(logReceiverAddr, "endpoint", "https://other.example.test"), "  endpoint = \"https://other.example.test\"\n"),
		step(resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(logReceiverAddr, "tls_server_name", "search"),
			resource.TestCheckResourceAttr(logReceiverAddr, "ca_certificate", "PEM\n"),
		), logEndpoint, "  ca_certificate = \"PEM\\n\"\n  tls_server_name = \"search\"\n"),
		step(resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(logReceiverAddr, "target_app_id", logTargetID),
			resource.TestCheckResourceAttr(logReceiverAddr, "target_port", "9200"),
			resource.TestCheckNoResourceAttr(logReceiverAddr, "endpoint"),
			cleared("endpoint", "ca_certificate", "tls_server_name"),
		), logTargetApp),
		step(resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckNoResourceAttr(logReceiverAddr, "target_app_id"),
			resource.TestCheckNoResourceAttr(logReceiverAddr, "target_port"),
			cleared("target_app_uuid", "target_port", "target_scheme"),
		), logEndpoint),
	)
}

func TestUnitLogReceiver_targetFromTheStart(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t, resource.TestStep{
		Config:           f.receiver(logTargetApp),
		ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
		Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckNoResourceAttr(logReceiverAddr, "credentials.type"),
			f.checkCredentials("lr1", map[string]any{"type": "none"}),
		),
	})
}

func TestUnitLogReceiver_credentials(t *testing.T) {
	f := newFakeLogAPI(t)
	aws := "  credentials = {\n    type = \"aws\"\n    access_key_id = \"id-secret\"\n    secret_access_key = \"key-secret\"\n    region = \"eu-west-1\"\n    service = \"es\"\n  }\n"
	change := func(parts string, want map[string]any) resource.TestStep {
		return resource.TestStep{
			Config:           f.receiver(logEndpoint, parts),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCredentials("lr1", want),
		}
	}
	elsewhere := change(aws, map[string]any{"type": "aws", "access_key_id": "id-secret", "secret_access_key": "key-secret", "region": "eu-west-1", "service": "es"})
	elsewhere.PreConfig = f.do(func() { f.receivers["lr1"].credentials = map[string]any{"type": "api_key", "api_key": "other"} })
	removed := change(aws, map[string]any{"type": "aws", "access_key_id": "id-secret", "secret_access_key": "key-secret", "region": "eu-west-1", "service": "es"})
	removed.PreConfig = f.do(func() { f.receivers["lr1"].credentials = map[string]any{"type": "none"} })
	added := change("", map[string]any{"type": "none"})
	added.PreConfig = f.do(func() { f.receivers["lr1"].credentials = map[string]any{"type": "api_key", "api_key": "other"} })
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, logBasic)},
		change(strings.Replace(logBasic, "hunter2-secret", "rotated", 1), map[string]any{"type": "basic", "username": "writer-name", "password": "rotated"}),
		change("  credentials = {\n    type = \"api_key\"\n    api_key = \"key\"\n  }\n", map[string]any{"type": "api_key", "api_key": "key"}),
		change(aws, map[string]any{"type": "aws", "access_key_id": "id-secret", "secret_access_key": "key-secret", "region": "eu-west-1", "service": "es"}),
		elsewhere,
		removed,
		change("", map[string]any{"type": "none"}),
		added,
	)
	for _, body := range f.bodies {
		if _, routing := body["cells"]; routing || body["name"] == nil {
			continue
		}
		if body["endpoint"] == nil || body["credentials"] == nil {
			t.Fatalf("credentials and endpoint must travel together: %v", body)
		}
	}
}

func TestUnitLogReceiver_switches(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t,
		resource.TestStep{
			Config:           f.receiver(logEndpoint, logBasic, "  projects = { p1 = \"off\" }\n  apps = { a1 = \"on\" }\n  services = { s1 = \"off\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(logReceiverAddr, "projects.p1", "off"),
				resource.TestCheckResourceAttr(logReceiverAddr, "default_on", "true"),
				f.checkCells("lr1", map[string]string{"p1": "off", "a1": "on", "s1": "off", "a2": "inherit"}),
				f.checkRequests("POST log_receivers", "PUT log_routing", "PATCH log_receivers/lr1"),
				func(*terraform.State) error {
					if f.bodies[0]["default_on"] != false || !reflect.DeepEqual(f.bodies[2], map[string]any{"default_on": true}) {
						return fmt.Errorf("the receiver must not be on before its exceptions are: %v", f.bodies)
					}
					return nil
				},
			),
		},
		resource.TestStep{
			PreConfig:        f.setCell("app", "a2", "lr1", "off"),
			Config:           f.receiver(logEndpoint, logBasic, "  projects = { p1 = \"off\" }\n  apps = { a1 = \"on\" }\n  services = { s1 = \"off\" }\n"),
			ConfigPlanChecks: expectNothing,
		},
		resource.TestStep{
			PreConfig:        f.do(f.clearLog),
			Config:           f.receiver(logEndpoint, logBasic, "  projects = { p1 = \"on\" }\n  apps = {}\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				f.checkCells("lr1", map[string]string{"p1": "on", "a1": "inherit", "s1": "inherit", "a2": "off"}),
				f.checkRequests("PUT log_routing"),
			),
		},
		resource.TestStep{
			PreConfig:        f.setCell("project", "p1", "lr1", "off"),
			Config:           f.receiver(logEndpoint, logBasic, "  projects = { p1 = \"on\" }\n  apps = {}\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"p1": "on"}),
		},
		resource.TestStep{
			PreConfig:        f.do(func() { delete(f.row("project", "p1").cells, "lr1") }),
			Config:           f.receiver(logEndpoint, logBasic, "  projects = { p1 = \"on\" }\n  apps = {}\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"p1": "on", "a2": "off"}),
		},
		resource.TestStep{
			Config:           f.receiver(logEndpoint, logBasic),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"p1": "inherit", "a2": "off"}),
		},
	)
}

func TestUnitLogReceiver_offsGoBeforeANewDestination(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, logBasic, "  apps = { a2 = \"off\" }\n")},
		resource.TestStep{
			PreConfig:        f.do(f.clearLog),
			Config:           f.receiver(logTargetApp, logBasic, "  apps = { a1 = \"off\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				f.checkRequests("PUT log_routing", "PATCH log_receivers/lr1", "PUT log_routing"),
				f.checkCells("lr1", map[string]string{"a1": "off", "a2": "inherit"}),
				func(*terraform.State) error {
					first := f.bodies[0]["cells"].([]any)
					if len(first) != 1 || first[0].(map[string]any)["value"] != "off" {
						return fmt.Errorf("first request = %v", first)
					}
					return nil
				},
			),
		},
	)
}

func TestUnitLogReceiver_freeTier(t *testing.T) {
	f := newFakeLogAPI(t)
	both := f.receiver(logEndpoint, "  apps = { free1 = \"on\", a1 = \"on\", a2 = \"off\" }\n")
	logSteps(t,
		resource.TestStep{
			Config:           both,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
			Check:            f.checkCells("lr1", map[string]string{"free1": "off automatic", "a1": "on", "a2": "off"}),
		},
		resource.TestStep{PreConfig: f.setFree("a1", true), Config: both, ConfigPlanChecks: expectNothing, Check: f.checkCells("lr1", map[string]string{"a1": "off automatic"})},
		resource.TestStep{PreConfig: f.setFree("a2", true), Config: both, ConfigPlanChecks: expectNothing},
		resource.TestStep{
			PreConfig:        f.setFree("a1", false),
			Config:           both,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"a1": "on", "free1": "off automatic"}),
		},
		resource.TestStep{
			Config:           f.receiver(logEndpoint, "  apps = { a1 = \"on\", free1 = \"off\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"a2": "off", "free1": "off automatic"}),
		},
		resource.TestStep{
			PreConfig:        f.setFree("free1", false),
			Config:           f.receiver(logEndpoint, "  apps = { a1 = \"on\", free1 = \"off\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"free1": "off"}),
		},
		resource.TestStep{
			PreConfig:        f.setFree("free1", true),
			Config:           f.receiver(logEndpoint, "  apps = { a1 = \"on\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"free1": "off"}),
		},
	)
}

func TestUnitLogReceiver_upgradedAppIsNoDrift(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint)
	logSteps(t,
		resource.TestStep{Config: cfg},
		resource.TestStep{PreConfig: f.setFree("free1", false), Config: cfg, ConfigPlanChecks: expectNothing, Check: f.checkCells("lr1", map[string]string{"free1": "off automatic"})},
	)
}

func TestUnitLogReceiver_goneRow(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, "  apps = { a1 = \"off\", a2 = \"on\" }\n")},
		resource.TestStep{
			PreConfig:   f.do(func() { f.rows = append(f.rows[:2], f.rows[3:]...) }),
			Config:      f.receiver(logEndpoint, "  apps = { a1 = \"off\", a2 = \"on\" }\n"),
			ExpectError: regexp.MustCompile(`(?s)workspace\s+has\s+no\s+app\s+a1`),
		},
		resource.TestStep{Config: f.receiver(logEndpoint, "  apps = { a2 = \"on\" }\n"), ConfigPlanChecks: expectNothing},
	)
}

func TestUnitLogReceiver_unknownAppCreatesNothing(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t, resource.TestStep{
		Config:      f.receiver(logEndpoint, "  apps = { nope = \"off\" }\n"),
		ExpectError: regexp.MustCompile(`(?s)workspace\s+has\s+no\s+app\s+nope`),
	})
	if f.created != 0 {
		t.Fatal("a receiver was created")
	}
}

func TestUnitLogReceiver_manyRows(t *testing.T) {
	f := newFakeLogAPI(t)
	var switches strings.Builder
	for i := range 1100 {
		uuid := fmt.Sprintf("many%d", i)
		f.rows = append(f.rows, &fakeLogRow{level: "app", uuid: uuid, name: uuid, storage: "inherit", cells: map[string]fakeCell{}})
		fmt.Fprintf(&switches, "    %s = \"off\"\n", uuid)
	}
	logSteps(t, resource.TestStep{
		Config:           f.receiver(logEndpoint, "  apps = {\n"+switches.String()+"  }\n"),
		ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
		Check:            f.checkCells("lr1", map[string]string{"many0": "off", "many1099": "off"}),
	})
	if n := f.count("PUT log_routing"); n != 3 {
		t.Fatalf("routing requests = %d", n)
	}
}

func TestUnitLogReceiver_import(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, logBasic, "  apps = { a1 = \"off\" }\n")
	logSteps(t,
		resource.TestStep{Config: cfg},
		resource.TestStep{
			ResourceName: logReceiverAddr, ImportState: true, ImportStateVerify: true,
			ImportStateVerifyIgnore: []string{"credentials.username", "credentials.password", "apps"},
		},
		resource.TestStep{
			ResourceName: logReceiverAddr, ImportState: true, ImportStateId: "lr1",
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				a := states[0].Attributes
				if a["credentials.type"] != "basic" || a["credentials.password"] != "" || a["credentials.username"] != "" || a["apps.%"] != "" && a["apps.%"] != "0" {
					return fmt.Errorf("imported %v", a)
				}
				return nil
			},
		},
	)
}

func TestUnitLogReceiver_applyAfterImport(t *testing.T) {
	f := newFakeLogAPI(t)
	f.receivers["lr9"] = &fakeLogReceiver{credentials: map[string]any{"type": "basic", "username": "old", "password": "old"}, fields: map[string]any{
		"uuid": "lr9", "name": "search", "kind": "opensearch", "enabled": true, "default_on": true, "sources": []any{"app"},
		"endpoint": "https://search.example.test:9200", "target_app_uuid": nil, "target_port": nil, "target_scheme": nil, "ca_certificate": nil, "tls_server_name": nil,
		"settings": map[string]any{"index": "logs-{app}", "mode": "index", "pipeline": "", "parse_json": false, "json_field": "json"},
	}}
	f.setCell("app", "a2", "lr9", "off")()
	cfg := f.receiver(logEndpoint, logBasic, "  sources = [\"app\"]\n  apps = { a1 = \"off\" }\n")
	logSteps(t,
		resource.TestStep{Config: cfg, ResourceName: logReceiverAddr, ImportState: true, ImportStateId: "lr9", ImportStatePersist: true},
		resource.TestStep{
			Config:           cfg,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				f.checkCredentials("lr9", map[string]any{"type": "basic", "username": "writer-name", "password": "hunter2-secret"}),
				f.checkCells("lr9", map[string]string{"a1": "off", "a2": "off"}),
			),
		},
	)
}

func TestUnitLogReceiver_disappears(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, logBasic, "  apps = { a1 = \"off\" }\n")
	logSteps(t,
		resource.TestStep{Config: cfg},
		resource.TestStep{
			PreConfig: f.do(func() {
				delete(f.receivers, "lr1")
				delete(f.row("app", "a1").cells, "lr1")
			}),
			Config:           cfg,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(logReceiverAddr, "id", "lr2"),
				f.checkCells("lr2", map[string]string{"a1": "off"}),
			),
		},
	)
}

func TestUnitLogReceiver_drift(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, logBasic)
	logSteps(t,
		resource.TestStep{Config: cfg},
		resource.TestStep{
			PreConfig: f.do(func() {
				fields := f.receivers["lr1"].fields
				fields["enabled"], fields["default_on"], fields["endpoint"], fields["sources"] = false, false, "https://moved.example.test", []any{"app"}
				fields["settings"].(map[string]any)["index"] = "moved"
			}),
			Config:           cfg,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: func(*terraform.State) error {
				fields := f.receivers["lr1"].fields
				if fields["enabled"] != true || fields["default_on"] != true || fields["endpoint"] != "https://search.example.test:9200" {
					return fmt.Errorf("not put back: %v", fields)
				}
				return nil
			},
		},
	)
}

func TestUnitLogReceiver_refusals(t *testing.T) {
	cases := map[string]struct {
		prepare func(*fakeLogAPI)
		parts   []string
		err     string
	}{
		"details":    {func(*fakeLogAPI) {}, []string{"  endpoint = \"https://internal.example.test\"\n", logBasic}, `endpoint\s+must\s+not\s+point\s+to\s+an\s+internal\s+address`},
		"permission": {func(f *fakeLogAPI) { f.refuse, f.refuseSay = 403, "You don't have permission: integrations" }, []string{logEndpoint}, `personal\s+API\s+token`},
		"old api":    {func(f *fakeLogAPI) { f.refuse, f.refuseSay = 404, "Not Found" }, []string{logEndpoint}, `may\s+not\s+offer\s+log\s+receivers`},
		"names only": {func(f *fakeLogAPI) { f.namesOnly = true }, []string{logEndpoint}, `access\s+to\s+every\s+project`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeLogAPI(t)
			tc.prepare(f)
			logSteps(t, resource.TestStep{Config: f.receiver(tc.parts...), ExpectError: regexp.MustCompile(tc.err)})
		})
	}
}

func TestUnitLogReceiver_validation(t *testing.T) {
	f := newFakeLogAPI(t)
	both := `(?s)exactly\s+one|Exactly\s+one`
	cases := map[string]struct {
		parts []string
		err   string
	}{
		"no destination":     {nil, both},
		"two destinations":   {[]string{logEndpoint, logTargetApp}, both},
		"target without":     {[]string{"  target_app_id = \"" + logTargetID + "\"\n"}, `target_port`},
		"uppercase target":   {[]string{strings.Replace(logTargetApp, logTargetID, strings.ToUpper(logTargetID), 1)}, `lowercase`},
		"port with endpoint": {[]string{logEndpoint, "  target_port = 1\n"}, `target_app_id`},
		"http endpoint":      {[]string{"  endpoint = \"http://x.example.test\"\n"}, `https\s+URL`},
		"source":             {[]string{logEndpoint, "  sources = [\"build\"]\n"}, `build`},
		"no sources":         {[]string{logEndpoint, "  sources = []\n"}, `at least 1`},
		"switch value":       {[]string{logEndpoint, "  apps = { a1 = \"inherit\" }\n"}, `inherit`},
		"private key":        {[]string{logEndpoint, "  ca_certificate = \"-----BEGIN PRIVATE KEY-----\"\n"}, `no\s+private\s+key`},
		"missing password":   {[]string{logEndpoint, "  credentials = {\n    type = \"basic\"\n    username = \"u\"\n  }\n"}, `need\s+password`},
		"wrong field":        {[]string{logEndpoint, strings.Replace(logBasic, "type", "api_key = \"k\"\n    type", 1)}, `do\s+not\s+use\s+api_key`},
		"no credential type": {[]string{logEndpoint, "  credentials = {\n    type = \"none\"\n  }\n"}, `none`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			logSteps(t, resource.TestStep{Config: f.receiver(tc.parts...), PlanOnly: true, ExpectError: regexp.MustCompile(tc.err)})
		})
	}
}

func TestUnitLogReceiver_unknownValuesValidate(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver("  endpoint = \"https://${terraform_data.a.output}.example.test\"\n",
		"  credentials = {\n    type = \"basic\"\n    username = \"u\"\n    password = terraform_data.a.output\n  }\n",
		"  apps = { (terraform_data.a.output) = \"off\" }\n") + "\nresource \"terraform_data\" \"a\" {\n  input = \"a1\"\n}\n"
	logSteps(t, resource.TestStep{
		Config:           cfg,
		ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
		Check:            f.checkCells("lr1", map[string]string{"a1": "off"}),
	})
}

func TestUnitLogReceiver_errorsHideCredentials(t *testing.T) {
	f := newFakeLogAPI(t)
	f.refuse, f.refuseSay = 422, "bad password hunter2-secret for writer-name"
	config := f.receiver(logEndpoint, logBasic)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		ErrorCheck: func(err error) error {
			if strings.Contains(err.Error(), "hunter2-secret") || strings.Contains(err.Error(), "writer-name") {
				t.Error("an error shows a credential")
			}
			return err
		},
		Steps: []resource.TestStep{{Config: config, ExpectError: regexp.MustCompile(`redacted`)}},
	})
	sent, _ := json.Marshal(f.bodies)
	if !strings.Contains(string(sent), "hunter2-secret") {
		t.Fatal("the credentials were not sent")
	}
}

func TestUnitLogReceiver_moveFromTwin(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, logBasic, "  apps = { a1 = \"off\" }\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		Steps: acctest.MoveSteps(cfg, logReceiverAddr, func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "credentials.password", "hunter2-secret")
		}),
	})
}

func (f *fakeLogAPI) checkOneReceiver() resource.TestCheckFunc {
	return func(*terraform.State) error {
		if len(f.receivers) != 1 {
			return fmt.Errorf("receivers left = %d, want 1", len(f.receivers))
		}
		return nil
	}
}

func (f *fakeLogAPI) stored(t *testing.T, uuid, field string) any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	receiver := f.receivers[uuid]
	if receiver == nil {
		t.Fatalf("receiver %s does not exist", uuid)
	}
	return receiver.fields[field]
}

func (f *fakeLogAPI) wantRequests(t *testing.T, want ...string) {
	t.Helper()
	if err := f.checkRequests(want...)(nil); err != nil {
		t.Fatal(err)
	}
}

func TestUnitLogReceiver_refusedSettingLeavesNoReceiver(t *testing.T) {
	region := strings.Replace(logTargetApp, "  target_port", "  default_on = false\n  target_port", 1)
	for name, tc := range map[string]struct {
		parts  []string
		reason string
	}{
		"free project": {[]string{logEndpoint, "  projects = { hobby = \"on\" }\n"}, `project\s+hobby\s+to\s+on:.*paid\s+application`},
		"no resource":  {[]string{logEndpoint, "  apps = { unplaced = \"on\" }\n"}, `app\s+unplaced\s+to\s+on`},
		"other region": {[]string{region, "  apps = { far = \"on\" }\n"}, `app\s+far\s+to\s+on:.*region`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeLogAPI(t)
			logSteps(t,
				resource.TestStep{Config: f.receiver(tc.parts...), ExpectError: regexp.MustCompile("(?s)" + tc.reason)},
				resource.TestStep{
					PreConfig: func() {
						f.wantRequests(t, "POST log_receivers", "PUT log_routing", "DELETE log_receivers/lr1")
						if f.bodies[0]["default_on"] != false {
							t.Fatalf("created on for the workspace: %v", f.bodies[0])
						}
					},
					Config:           f.receiver(tc.parts[0]),
					ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
				},
			)
		})
	}
}

func TestUnitLogReceiver_failedTurnOnLeavesNoReceiver(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, "  apps = { a1 = \"off\" }\n")
	f.failOn("PATCH log_receivers/lr1", 1)
	logSteps(t,
		resource.TestStep{Config: cfg, ExpectError: regexp.MustCompile(`refused\s+for\s+the\s+test`)},
		resource.TestStep{
			PreConfig: func() {
				f.wantRequests(t, "POST log_receivers", "PUT log_routing", "PATCH log_receivers/lr1", "DELETE log_receivers/lr1")
			},
			Config:           cfg,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate),
			Check:            resource.TestCheckResourceAttr(logReceiverAddr, "default_on", "true"),
		},
	)
}

func TestUnitLogReceiver_failedCleanUpKeepsItOffAndInState(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, "  apps = { a1 = \"on\", a2 = \"off\" }\n")
	f.failOn("PUT log_routing", 1)
	f.failOn("DELETE log_receivers/lr1", 1)
	logSteps(t,
		resource.TestStep{Config: cfg, ExpectError: regexp.MustCompile(`(?s)refused\s+for\s+the\s+test.*could\s+not\s+be\s+deleted`)},
		resource.TestStep{
			PreConfig: func() {
				if f.stored(t, "lr1", "default_on") != false {
					t.Fatal("the receiver is on for the workspace")
				}
			},
			Config:           cfg,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionReplace),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(logReceiverAddr, "id", "lr2"),
				f.checkOneReceiver(),
				f.checkCells("lr2", map[string]string{"a1": "on", "a2": "off"}),
			),
		},
	)
}

func TestUnitLogReceiver_failedOffStopsTheUpdate(t *testing.T) {
	f := newFakeLogAPI(t)
	after := f.receiver(logTargetApp, logBasic, "  apps = { a2 = \"off\" }\n")
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, logBasic)},
		resource.TestStep{
			PreConfig:   f.do(func() { f.clearLog(); f.failOn("PUT log_routing", 1) }),
			Config:      after,
			ExpectError: regexp.MustCompile(`refused\s+for\s+the\s+test`),
		},
		resource.TestStep{
			PreConfig:        func() { f.wantRequests(t, "PUT log_routing") },
			Config:           after,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"a2": "off"}),
		},
	)
}

func TestUnitLogReceiver_inheritOverOnGoesBeforeANewDestination(t *testing.T) {
	f := newFakeLogAPI(t)
	before := "  default_on = false\n  apps = { a1 = \"on\", a2 = \"off\" }\n"
	after := "  default_on = false\n  projects = { p1 = \"on\" }\n"
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, logBasic, before)},
		resource.TestStep{
			PreConfig:   f.do(func() { f.clearLog(); f.failOn("PUT log_routing", 2) }),
			Config:      f.receiver(logTargetApp, logBasic, after),
			ExpectError: regexp.MustCompile(`refused\s+for\s+the\s+test`),
		},
		resource.TestStep{
			PreConfig: func() {
				f.wantRequests(t, "PUT log_routing", "PATCH log_receivers/lr1", "PUT log_routing")
				if err := f.checkCells("lr1", map[string]string{"a1": "inherit", "a2": "off", "p1": "inherit"})(nil); err != nil {
					t.Fatal(err)
				}
				if got := sentCells(f.bodies[0]); !reflect.DeepEqual(got, map[string]any{"a1": "inherit"}) {
					t.Fatalf("written before the destination = %v", got)
				}
				if got := sentCells(f.bodies[2]); !reflect.DeepEqual(got, map[string]any{"a2": "inherit", "p1": "on"}) {
					t.Fatalf("written after the destination = %v", got)
				}
			},
			Config:           f.receiver(logTargetApp, logBasic, after),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"a1": "inherit", "a2": "inherit", "p1": "on"}),
		},
	)
}

func TestUnitLogReceiver_onlySettingsChangeInOneRequest(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, "  default_on = false\n  apps = { a1 = \"on\", a2 = \"off\" }\n")},
		resource.TestStep{
			PreConfig:        f.do(f.clearLog),
			Config:           f.receiver(logEndpoint, "  default_on = false\n  projects = { p1 = \"on\" }\n  services = { s1 = \"off\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: resource.ComposeAggregateTestCheckFunc(
				f.checkRequests("PUT log_routing"),
				f.checkCells("lr1", map[string]string{"a1": "inherit", "a2": "inherit", "p1": "on", "s1": "off"}),
			),
		},
	)
}

func TestUnitLogReceiver_revertAfterAFailedUpdate(t *testing.T) {
	rotated := strings.Replace(logBasic, "hunter2-secret", "rotated", 1)
	first := "  apps = { a1 = \"off\" }\n"
	for name, tc := range map[string]struct {
		request string
		nth     int
	}{
		"after the receiver": {"PUT log_routing", 2},
		"at the receiver":    {"PATCH log_receivers/lr1", 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeLogAPI(t)
			before := f.receiver(logEndpoint, logBasic, first)
			logSteps(t,
				resource.TestStep{Config: before},
				resource.TestStep{
					PreConfig:   f.do(func() { f.failOn(tc.request, tc.nth) }),
					Config:      f.receiver(logEndpoint, rotated, "  apps = { a1 = \"on\", a2 = \"off\" }\n"),
					ExpectError: regexp.MustCompile(`refused\s+for\s+the\s+test`),
				},
				resource.TestStep{
					Config:           before,
					ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
					Check: resource.ComposeAggregateTestCheckFunc(
						f.checkCredentials("lr1", map[string]any{"type": "basic", "username": "writer-name", "password": "hunter2-secret"}),
						f.checkCells("lr1", map[string]string{"a1": "off", "a2": "inherit"}),
					),
				},
			)
		})
	}
}

func TestUnitLogReceiver_failedDeleteKeepsState(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint)
	logSteps(t,
		resource.TestStep{Config: cfg},
		resource.TestStep{
			PreConfig:   f.do(func() { f.failOn("DELETE log_receivers/lr1", 1) }),
			Config:      cfg,
			Destroy:     true,
			ExpectError: regexp.MustCompile(`refused\s+for\s+the\s+test`),
		},
		resource.TestStep{Config: cfg, ConfigPlanChecks: expectNothing, Check: resource.TestCheckResourceAttr(logReceiverAddr, "id", "lr1")},
	)
}

func TestUnitLogReceiver_targetRules(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t,
		resource.TestStep{
			Config:      f.receiver(strings.Replace(logTargetApp, logTargetID, logPrivateTargetID, 1)),
			ExpectError: regexp.MustCompile(`(?s)must\s+not\s+be\s+attached\s+to\s+a\s+private\s+network`),
		},
		resource.TestStep{Config: f.receiver(logEndpoint, "  apps = { far = \"on\" }\n")},
		resource.TestStep{
			Config:      f.receiver(logTargetApp, "  apps = { far = \"on\" }\n"),
			ExpectError: regexp.MustCompile(`(?s)is\s+in\s+another\s+region`),
		},
		resource.TestStep{
			Config:           f.receiver(logTargetApp),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"far": "inherit"}),
		},
	)
}

func TestUnitLogReceiver_nullIsNotNamed(t *testing.T) {
	f := newFakeLogAPI(t)
	quiet := f.receiver(logEndpoint, "  apps = { a1 = null, a2 = \"off\" }\n")
	logSteps(t,
		resource.TestStep{Config: quiet, ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionCreate), Check: f.checkCells("lr1", map[string]string{"a1": "inherit", "a2": "off"})},
		resource.TestStep{PreConfig: f.setCell("app", "a1", "lr1", "on"), Config: quiet, ConfigPlanChecks: expectNothing},
		resource.TestStep{
			Config:           f.receiver(logEndpoint, "  apps = { a1 = \"off\", a2 = \"off\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkCells("lr1", map[string]string{"a1": "off"}),
		},
		resource.TestStep{Config: quiet, ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate), Check: f.checkCells("lr1", map[string]string{"a1": "inherit", "a2": "off"})},
	)
}

func TestUnitLogReceiver_repeatedSources(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.receiver(logEndpoint, "  sources = [\"app\"]\n")
	logSteps(t,
		resource.TestStep{Config: cfg},
		resource.TestStep{
			PreConfig:        f.do(func() { f.receivers["lr1"].fields["sources"] = []any{"app", "worker", "app"} }),
			Config:           cfg,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
		},
	)
}

func sentCells(body map[string]any) map[string]any {
	out := map[string]any{}
	cells, _ := body["cells"].([]any)
	for _, c := range cells {
		cell := c.(map[string]any)
		out[cell["uuid"].(string)] = cell["value"]
	}
	return out
}

func (f *fakeLogAPI) checkUpdate(early, late map[string]any, wentOff ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		want := []string{"PATCH log_receivers/lr1"}
		sent := []map[string]any{{}}
		if early != nil {
			want, sent = append([]string{"PUT log_routing"}, want...), append([]map[string]any{early}, sent...)
		}
		if late != nil {
			want, sent = append(want, "PUT log_routing"), append(sent, late)
		}
		if err := f.checkRequests(want...)(nil); err != nil {
			return err
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		for i, cells := range sent {
			if got := sentCells(f.bodies[i]); !reflect.DeepEqual(got, cells) {
				return fmt.Errorf("settings in request %d = %v, want %v", i+1, got, cells)
			}
		}
		if !slices.Equal(f.wentOff, wentOff) {
			return fmt.Errorf("turned off = %q, want %q", f.wentOff, wentOff)
		}
		return nil
	}
}

func TestUnitLogReceiver_movedOnStaysOn(t *testing.T) {
	const quiet, app, project = "  default_on = false\n", "  apps = { a1 = \"on\" }\n", "  projects = { p1 = \"on\" }\n"
	const all = "  apps = { a1 = \"on\", a2 = \"on\", far = \"on\", \"" + logTargetID + "\" = \"on\", \"" + logPrivateTargetID + "\" = \"on\" }\n  services = { s1 = \"on\" }\n"
	on := map[string]any{"a1": "on", "a2": "on", "far": "on", "s1": "on", logTargetID: "on", logPrivateTargetID: "on"}
	up := map[string]any{"p1": "inherit"}
	for uuid := range on {
		up[uuid] = "on"
	}
	for name, tc := range map[string]struct {
		before, after string
		stored        bool
		early, late   map[string]any
	}{
		"app to project":        {quiet + app, quiet + project, false, nil, map[string]any{"a1": "inherit", "p1": "on"}},
		"app to stored project": {quiet + app, quiet, true, nil, map[string]any{"a1": "inherit"}},
		"project to apps":       {quiet + project, quiet + all, false, up, nil},
		"app to default":        {quiet + app, "", false, nil, map[string]any{"a1": "inherit"}},
		"default to apps":       {"", quiet + all, false, on, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeLogAPI(t)
			after := f.receiver(logEndpoint, "  sources = [\"app\"]\n", tc.after)
			logSteps(t,
				resource.TestStep{Config: f.receiver(logEndpoint, tc.before)},
				resource.TestStep{
					PreConfig: func() {
						if tc.stored {
							f.setCell("project", "p1", "lr1", "on")()
						}
						f.do(func() { f.clearLog(); f.failOn("PATCH log_receivers/lr1", 1) })()
					},
					Config:      after,
					ExpectError: regexp.MustCompile(`refused\s+for\s+the\s+test`),
				},
				resource.TestStep{
					PreConfig: func() {
						if err := f.checkUpdate(tc.early, nil)(nil); err != nil {
							t.Fatal(err)
						}
						f.do(f.clearLog)()
					},
					Config:           after,
					ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
					Check:            f.checkUpdate(nil, tc.late),
				},
			)
		})
	}
}

func TestUnitLogReceiver_offBeforeAnyReceiverChange(t *testing.T) {
	const quiet, on = "  default_on = false\n", "  apps = { a1 = \"on\" }\n"
	index := func(config string) string { return strings.Replace(config, "logs-{app}", "other-{app}", 1) }
	same := func(config string) string { return config }
	for name, tc := range map[string]struct {
		before, after string
		change        func(string) string
		early         map[string]any
		wentOff       []string
	}{
		"turned on by default": {quiet, "  apps = { a1 = \"off\" }\n", same, map[string]any{"a1": "off"}, nil},
		"enabled":              {"  enabled = false\n", "  apps = { a1 = \"off\" }\n", same, map[string]any{"a1": "off"}, []string{"a1"}},
		"new credentials":      {quiet + on, quiet + logBasic, same, map[string]any{"a1": "inherit"}, []string{"a1"}},
		"new index":            {quiet + on, quiet, index, map[string]any{"a1": "inherit"}, []string{"a1"}},
		"more sources":         {quiet + on, quiet + "  sources = [\"app\", \"database\"]\n", same, map[string]any{"a1": "inherit"}, []string{"a1"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeLogAPI(t)
			logSteps(t,
				resource.TestStep{Config: f.receiver(logEndpoint, tc.before)},
				resource.TestStep{
					PreConfig:        f.do(f.clearLog),
					Config:           tc.change(f.receiver(logEndpoint, tc.after)),
					ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
					Check:            f.checkUpdate(tc.early, nil, tc.wentOff...),
				},
			)
		})
	}
}

func TestUnitLogReceiver_newTargetAndAppOfAnotherRegion(t *testing.T) {
	f := newFakeLogAPI(t)
	app := f.receiver(logEndpoint, "  default_on = false\n  apps = { far = \"on\" }\n")
	logSteps(t,
		resource.TestStep{Config: app},
		resource.TestStep{
			PreConfig:        f.do(f.clearLog),
			Config:           f.receiver(logTargetApp, "  default_on = false\n  projects = { p1 = \"on\" }\n"),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkUpdate(map[string]any{"far": "inherit"}, map[string]any{"p1": "on"}, "far"),
		},
		resource.TestStep{
			PreConfig:        f.do(f.clearLog),
			Config:           app,
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check:            f.checkUpdate(map[string]any{"p1": "inherit"}, map[string]any{"far": "on"}, "a1", "a2", "s1", "far", logTargetID, logPrivateTargetID),
		},
	)
}

func TestUnitLogReceiver_manyMovedOnsStayOn(t *testing.T) {
	f := newFakeLogAPI(t)
	f.rows = slices.DeleteFunc(f.rows, func(row *fakeLogRow) bool { return row.project == "p1" })
	var apps strings.Builder
	for i := range 1100 {
		uuid := fmt.Sprintf("many%d", i)
		f.rows = append(f.rows, &fakeLogRow{level: "app", uuid: uuid, name: uuid, project: "p1", region: "eu", storage: "inherit", cells: map[string]fakeCell{}})
		fmt.Fprintf(&apps, "    %s = \"on\"\n", uuid)
	}
	project := f.receiver(logEndpoint, "  default_on = false\n  projects = { p1 = \"on\" }\n")
	single := "  default_on = false\n  apps = {\n" + apps.String() + "  }\n"
	stayedOn := func(*terraform.State) error {
		if len(f.wentOff) > 0 {
			return fmt.Errorf("%d apps were turned off", len(f.wentOff))
		}
		return nil
	}
	logSteps(t,
		resource.TestStep{Config: project},
		resource.TestStep{Config: f.receiver(logEndpoint, "  sources = [\"app\"]\n", single), Check: stayedOn},
		resource.TestStep{Config: f.receiver(logEndpoint, "  sources = [\"app\"]\n", "  default_on = false\n  projects = { p1 = \"on\" }\n"), Check: stayedOn},
	)
}

func TestUnitLogReceiver_projectInheritsBeforeItsManyApps(t *testing.T) {
	f := newFakeLogAPI(t)
	f.rows = slices.DeleteFunc(f.rows, func(row *fakeLogRow) bool { return row.project == "p1" })
	named := "  projects = { p1 = \"off\" }\n"
	for _, level := range []string{"app", "service"} {
		named += "  " + level + "s = {\n"
		for i := range 600 {
			uuid := fmt.Sprintf("%s%d", level, i)
			f.rows = append(f.rows, &fakeLogRow{level: level, uuid: uuid, name: uuid, project: "p1", region: "eu", storage: "inherit", cells: map[string]fakeCell{}})
			named += fmt.Sprintf("    %s = \"on\"\n", uuid)
		}
		named += "  }\n"
	}
	logSteps(t,
		resource.TestStep{Config: f.receiver(logEndpoint, named)},
		resource.TestStep{
			PreConfig:        f.do(f.clearLog),
			Config:           f.receiver(logEndpoint),
			ConfigPlanChecks: expectAction(logReceiverAddr, plancheck.ResourceActionUpdate),
			Check: func(*terraform.State) error {
				if len(f.requests) != 3 || len(f.wentOff) > 0 {
					return fmt.Errorf("%d requests turned off %d apps and services", len(f.requests), len(f.wentOff))
				}
				return nil
			},
		},
	)
}
