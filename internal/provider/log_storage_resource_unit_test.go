package provider_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

const logStorageAddr = "lyngbak_log_storage.t"

func (f *fakeLogAPI) storage(scope, id, value string) string {
	at := ""
	if id != "" {
		at = fmt.Sprintf("  scope_id = %q\n", id)
	}
	return f.provider() + fmt.Sprintf("\nresource \"lyngbak_log_storage\" \"t\" {\n  scope = %q\n%s  value = %q\n}\n", scope, at, value)
}

func (f *fakeLogAPI) checkStorage(level, uuid, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if got := f.row(level, uuid).storage; got != want {
			return fmt.Errorf("storage of %s = %q, want %q", uuid, got, want)
		}
		return nil
	}
}

func TestUnitLogStorage_scopes(t *testing.T) {
	for _, tc := range []struct{ level, uuid, scopeID, id, after string }{
		{"workspace", "ws1", "", "workspace", "on"},
		{"project", "p1", "p1", "project/p1", "inherit"},
		{"app", "a1", "a1", "app/a1", "inherit"},
		{"service", "s1", "s1", "service/s1", "inherit"},
	} {
		t.Run(tc.level, func(t *testing.T) {
			f := newFakeLogAPI(t)
			off := f.storage(tc.level, tc.scopeID, "off")
			logSteps(t,
				resource.TestStep{
					Config:           off,
					ConfigPlanChecks: expectAction(logStorageAddr, plancheck.ResourceActionCreate),
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr(logStorageAddr, "id", tc.id),
						f.checkStorage(tc.level, tc.uuid, "off"),
					),
				},
				resource.TestStep{ResourceName: logStorageAddr, ImportState: true, ImportStateVerify: true},
				resource.TestStep{
					Config:           f.storage(tc.level, tc.scopeID, "on"),
					ConfigPlanChecks: expectAction(logStorageAddr, plancheck.ResourceActionUpdate),
					Check:            f.checkStorage(tc.level, tc.uuid, "on"),
				},
				resource.TestStep{
					PreConfig:        f.do(func() { f.row(tc.level, tc.uuid).storage = "off" }),
					Config:           f.storage(tc.level, tc.scopeID, "on"),
					ConfigPlanChecks: expectAction(logStorageAddr, plancheck.ResourceActionUpdate),
				},
				resource.TestStep{Config: off},
			)
			if got := f.row(tc.level, tc.uuid).storage; got != tc.after {
				t.Fatalf("storage after destroy = %q, want %q", got, tc.after)
			}
		})
	}
}

func TestUnitLogStorage_otherScopeReplaces(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t,
		resource.TestStep{Config: f.storage("app", "a1", "off")},
		resource.TestStep{
			Config:           f.storage("app", "a2", "off"),
			ConfigPlanChecks: expectAction(logStorageAddr, plancheck.ResourceActionReplace),
			Check:            resource.ComposeAggregateTestCheckFunc(f.checkStorage("app", "a1", "inherit"), f.checkStorage("app", "a2", "off")),
		},
	)
}

func TestUnitLogStorage_clearedElsewhere(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.storage("app", "a1", "off")
	logSteps(t,
		resource.TestStep{Config: cfg},
		resource.TestStep{
			PreConfig:        f.do(func() { f.row("app", "a1").storage = "inherit" }),
			Config:           cfg,
			ConfigPlanChecks: expectAction(logStorageAddr, plancheck.ResourceActionCreate),
			Check:            f.checkStorage("app", "a1", "off"),
		},
	)
}

func TestUnitLogStorage_appGone(t *testing.T) {
	f := newFakeLogAPI(t)
	logSteps(t,
		resource.TestStep{Config: f.storage("app", "a1", "off")},
		resource.TestStep{
			PreConfig:          f.do(func() { f.rows = append(f.rows[:2], f.rows[3:]...) }),
			RefreshState:       true,
			ExpectNonEmptyPlan: true,
		},
		resource.TestStep{Config: f.storage("app", "a1", "off"), ExpectError: regexp.MustCompile(`(?s)workspace\s+has\s+no\s+app\s+a1`)},
	)
}

func TestUnitLogStorage_freeTier(t *testing.T) {
	f := newFakeLogAPI(t)
	cfg := f.storage("app", "a1", "off")
	logSteps(t,
		resource.TestStep{Config: f.storage("app", "free1", "off"), ExpectError: regexp.MustCompile(`(?s)app\s+free1\s+to\s+off:\s+Log\s+storage\s+cannot\s+be\s+turned\s+off`)},
		resource.TestStep{Config: f.storage("project", "hobby", "off"), ExpectError: regexp.MustCompile(`(?s)project\s+hobby\s+to\s+off:.*paid\s+application`)},
		resource.TestStep{Config: cfg},
		resource.TestStep{PreConfig: f.setFree("a1", true), Config: cfg, ConfigPlanChecks: expectNothing, Check: f.checkStorage("app", "a1", "off")},
	)
	if got := f.row("app", "a1").storage; got != "inherit" {
		t.Fatalf("storage after destroy = %q", got)
	}
}

func TestUnitLogStorage_validation(t *testing.T) {
	f := newFakeLogAPI(t)
	for name, tc := range map[string]struct{ config, err string }{
		"workspace with id": {f.storage("workspace", "a1", "off"), `takes\s+no\s+scope_id`},
		"app without id":    {f.storage("app", "", "off"), `needs\s+its\s+UUID`},
		"scope":             {f.storage("addon", "a1", "off"), `addon`},
		"value":             {f.storage("app", "a1", "inherit"), `inherit`},
	} {
		t.Run(name, func(t *testing.T) {
			logSteps(t, resource.TestStep{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.err)})
		})
	}
}

func TestUnitLogStorage_badImport(t *testing.T) {
	f := newFakeLogAPI(t)
	for _, id := range []string{"a1", "addon/a1", "app/", "app/a1/b"} {
		logSteps(t, resource.TestStep{
			Config: f.storage("app", "a1", "off"), ResourceName: logStorageAddr, ImportState: true, ImportStateId: id,
			ExpectError: regexp.MustCompile(`(?s)expected\s+workspace`),
		})
	}
}

func TestUnitLogStorage_moveFromTwin(t *testing.T) {
	f := newFakeLogAPI(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		Steps: acctest.MoveSteps(f.storage("app", "a1", "off"), logStorageAddr, func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "value", "off")
		}),
	})
}

func TestUnitLogStorage_offWaitsForTheReceiver(t *testing.T) {
	f := newFakeLogAPI(t)
	storage := strings.TrimPrefix(f.storage("workspace", "", "off"), f.provider())
	cfg := f.receiver(logEndpoint, "  apps = { a1 = \"on\" }\n") + strings.Replace(storage, "}\n", "  depends_on = [lyngbak_log_receiver.t]\n}\n", 1)
	f.failOn("PATCH log_receivers/lr1", 1)
	logSteps(t,
		resource.TestStep{Config: cfg, ExpectError: regexp.MustCompile(`refused\s+for\s+the\s+test`)},
		resource.TestStep{
			PreConfig: func() {
				if err := f.checkStorage("workspace", "ws1", "on")(nil); err != nil {
					t.Fatal(err)
				}
				f.do(f.clearLog)()
			},
			Config: cfg,
			Check:  f.checkStorage("workspace", "ws1", "off"),
		},
	)
	if n := len(f.requests); n < 2 || f.requests[n-2] != "PUT log_routing" || f.requests[n-1] != "DELETE log_receivers/lr2" {
		t.Fatalf("destroy order = %q", f.requests)
	}
}
