package provider_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type fakePreviewAPI struct {
	mu     sync.Mutex
	config map[string]any
	puts   []map[string]any
	server *httptest.Server
}

func newFakePreviewAPI() *fakePreviewAPI {
	f := &fakePreviewAPI{}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakePreviewAPI) defaults() map[string]any {
	return map[string]any{
		"enabled": false, "resource_mode": "parent", "resource_id": nil, "project_id": nil,
		"trigger_mode": "pull_request", "trigger_filter": "auto", "trigger_label": nil, "branch_pattern": nil, "pr_name_pattern": nil,
		"auto_deploy_on_push": true, "cleanup_on_pr_merge": true, "cleanup_on_pr_close": false, "cleanup_on_branch_delete": false,
		"cleanup_on_inactivity": false, "inactivity_days": float64(14), "retention_days": float64(7), "retention_mode": "after_pr_close",
		"comment_on_github": true, "clone_settings": map[string]any{},
		"created_at": "2026-11-03T10:00:00Z", "updated_at": "2026-11-03T10:00:00Z",
	}
}

func (f *fakePreviewAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		fmt.Fprintf(w, `{"error":%q}`, msg)
	}
	const prefix = "/api/v1/apps/"
	rest, ok := strings.CutPrefix(r.URL.Path, prefix)
	app, tail, _ := strings.Cut(rest, "/")
	if !ok || tail != "preview_environments/config" {
		fail(http.StatusNotFound, "not found")
		return
	}
	switch app {
	case "missing":
		fail(http.StatusNotFound, "App not found")
		return
	case "stacked":
		fail(http.StatusForbidden, "Preview environments are not available for stack-managed applications.")
		return
	case "app1":
	default:
		fail(http.StatusNotFound, "App not found")
		return
	}
	switch r.Method {
	case http.MethodGet:
		if f.config == nil {
			fail(http.StatusNotFound, "Preview environment config not found")
			return
		}
		_ = json.NewEncoder(w).Encode(f.config)
	case http.MethodPut:
		in := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.puts = append(f.puts, in)
		if f.config == nil {
			f.config = f.defaults()
		}
		for k, v := range in {
			switch k {
			case "resource_id", "project_id", "trigger_label", "branch_pattern", "pr_name_pattern":
				if v == "" {
					v = nil
				}
			}
			f.config[k] = v
		}
		if f.config["trigger_mode"] == "every_branch" {
			f.config["comment_on_github"] = false
		}
		_ = json.NewEncoder(w).Encode(f.config)
	}
}

func (f *fakePreviewAPI) provider() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}
`, f.server.URL)
}

func (f *fakePreviewAPI) appConfig(app, extra string) string {
	return f.provider() + fmt.Sprintf(`
resource "lyngbak_app_preview_environments" "t" {
  app_id = %q
%s
}
`, app, extra)
}

func TestUnitAppPreviewEnvironments_lifecycle(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	addr := "lyngbak_app_preview_environments.t"
	cfg := f.appConfig("app1", "  enabled = true\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "app1"),
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestCheckResourceAttr(addr, "resource_mode", "parent"),
					resource.TestCheckResourceAttr(addr, "trigger_mode", "pull_request"),
					resource.TestCheckResourceAttr(addr, "trigger_filter", "auto"),
					resource.TestCheckResourceAttr(addr, "retention_days", "7"),
					resource.TestCheckResourceAttr(addr, "inactivity_days", "14"),
					resource.TestCheckResourceAttr(addr, "comment_on_github", "true"),
					resource.TestCheckResourceAttr(addr, "clone_variables", "true"),
					resource.TestCheckResourceAttr(addr, "clone_security", "true"),
					resource.TestCheckNoResourceAttr(addr, "resource_id"),
					resource.TestCheckNoResourceAttr(addr, "project_id"),
					resource.TestCheckNoResourceAttr(addr, "trigger_label"),
					func(_ *terraform.State) error {
						if len(f.puts) != 1 || len(f.puts[0]) != 1 || f.puts[0]["enabled"] != true {
							return fmt.Errorf("create requests = %v", f.puts)
						}
						return nil
					},
				),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: f.appConfig("app1", `  enabled = true
  trigger_filter = "label"
  trigger_label = "preview"
  retention_days = 3
  retention_mode = "from_creation"
  cleanup_on_pr_close = true
  project_id = "proj1"
  clone_variables = false
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "trigger_filter", "label"),
					resource.TestCheckResourceAttr(addr, "trigger_label", "preview"),
					resource.TestCheckResourceAttr(addr, "retention_days", "3"),
					resource.TestCheckResourceAttr(addr, "retention_mode", "from_creation"),
					resource.TestCheckResourceAttr(addr, "cleanup_on_pr_close", "true"),
					resource.TestCheckResourceAttr(addr, "project_id", "proj1"),
					resource.TestCheckResourceAttr(addr, "clone_variables", "false"),
					resource.TestCheckResourceAttr(addr, "clone_secret_files", "true"),
					func(_ *terraform.State) error {
						clone, _ := f.config["clone_settings"].(map[string]any)
						if clone["clone_variables"] != false {
							return fmt.Errorf("clone_settings = %v", f.config["clone_settings"])
						}
						return nil
					},
				),
			},
			{
				Config: f.appConfig("app1", `  enabled = true
  trigger_filter = "label"
  trigger_label = "preview"
  retention_days = 3
  retention_mode = "from_creation"
  cleanup_on_pr_close = true
  clone_variables = false
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "project_id"),
					func(_ *terraform.State) error {
						last := f.puts[len(f.puts)-1]
						if last["project_id"] != "" {
							return fmt.Errorf("project_id not cleared: %v", last)
						}
						if _, ok := last["clone_settings"]; ok {
							return fmt.Errorf("unchanged clone settings resent: %v", last)
						}
						return nil
					},
				),
			},
		},
	})
	if f.config["enabled"] != false || f.config["trigger_label"] != "preview" || f.config["retention_days"] != float64(3) {
		t.Fatalf("destroy must only disable: %v", f.config)
	}
}

func TestUnitAppPreviewEnvironments_cloneSettingsKeepServerKeys(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	f.config = f.defaults()
	f.config["clone_settings"] = map[string]any{"addons": map[string]any{"7": map[string]any{"clone": true}}}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.appConfig("app1", "  clone_security = false\n"),
				Check: func(_ *terraform.State) error {
					clone, _ := f.config["clone_settings"].(map[string]any)
					if clone["clone_security"] != false || clone["addons"] == nil {
						return fmt.Errorf("clone_settings = %v", f.config["clone_settings"])
					}
					return nil
				},
			},
		},
	})
}

func TestUnitAppPreviewEnvironments_everyBranchNullsComments(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	addr := "lyngbak_app_preview_environments.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.appConfig("app1", "  trigger_mode = \"every_branch\"\n"),
				Check:  resource.TestCheckResourceAttr(addr, "comment_on_github", "false"),
			},
			{
				Config:           f.appConfig("app1", "  trigger_mode = \"every_branch\"\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config: f.appConfig("app1", "  trigger_mode = \"pull_request\"\n"),
				Check:  resource.TestCheckResourceAttr(addr, "comment_on_github", "false"),
			},
			{
				Config: f.appConfig("app1", "  trigger_mode = \"pull_request\"\n  comment_on_github = true\n"),
				Check:  resource.TestCheckResourceAttr(addr, "comment_on_github", "true"),
			},
			{
				Config: f.appConfig("app1", "  trigger_mode = \"every_branch\"\n"),
				Check:  resource.TestCheckResourceAttr(addr, "comment_on_github", "false"),
			},
		},
	})
}

func TestUnitAppPreviewEnvironments_import(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	addr := "lyngbak_app_preview_environments.t"
	cfg := f.appConfig("app1", "  enabled = true\n  resource_mode = \"existing\"\n  resource_id = \"res1\"\n  trigger_filter = \"branch_pattern\"\n  branch_pattern = \"feature/*\"\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
}

func TestUnitAppPreviewEnvironments_disappears(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	cfg := f.appConfig("app1", "  enabled = true\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() { f.mu.Lock(); f.config = nil; f.mu.Unlock() },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("lyngbak_app_preview_environments.t", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestUnitAppPreviewEnvironments_unknownApp(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.appConfig("missing", "  enabled = true\n"), ExpectError: regexp.MustCompile(`(?s)App\s+"missing"\s+not\s+found`)},
			{Config: f.appConfig("stacked", "  enabled = true\n"), ExpectError: regexp.MustCompile(`stack-managed`)},
		},
	})
}

func TestUnitAppPreviewEnvironments_validation(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	cases := map[string]struct {
		extra string
		err   string
	}{
		"existing without resource":  {"  resource_mode = \"existing\"\n", `resource_id is required`},
		"label filter without label": {"  trigger_filter = \"label\"\n", `trigger_label is required`},
		"branch filter":              {"  trigger_filter = \"branch_pattern\"\n", `branch_pattern is required`},
		"title filter":               {"  trigger_filter = \"pr_name_pattern\"\n", `pr_name_pattern is required`},
		"comments in every_branch":   {"  trigger_mode = \"every_branch\"\n  comment_on_github = true\n", `forced off`},
		"bad mode":                   {"  resource_mode = \"other\"\n", `resource_mode`},
		"bad retention mode":         {"  retention_mode = \"forever\"\n", `retention_mode`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories,
				Steps:                    []resource.TestStep{{Config: f.appConfig("app1", tc.extra), PlanOnly: true, ExpectError: regexp.MustCompile(tc.err)}},
			})
		})
	}
}

func TestUnitAppPreviewEnvironments_createOverExistingConfig(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	f.config = f.defaults()
	f.config["trigger_filter"] = "label"
	f.config["trigger_label"] = "preview"
	f.config["branch_pattern"] = "feature/*"
	f.config["project_id"] = "proj9"
	f.config["resource_id"] = "res9"
	f.config["clone_settings"] = map[string]any{"addons": map[string]any{"7": map[string]any{"clone": true}}}
	addr := "lyngbak_app_preview_environments.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.appConfig("app1", "  enabled = true\n  trigger_filter = \"auto\"\n  clone_variables = false\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "trigger_filter", "auto"),
					resource.TestCheckNoResourceAttr(addr, "trigger_label"),
					resource.TestCheckNoResourceAttr(addr, "branch_pattern"),
					resource.TestCheckNoResourceAttr(addr, "project_id"),
					resource.TestCheckNoResourceAttr(addr, "resource_id"),
					func(_ *terraform.State) error {
						clone, _ := f.config["clone_settings"].(map[string]any)
						if clone["addons"] == nil || clone["clone_variables"] != false {
							return fmt.Errorf("clone_settings = %v", f.config["clone_settings"])
						}
						return nil
					},
				),
			},
			{Config: f.appConfig("app1", "  enabled = true\n  trigger_filter = \"auto\"\n  clone_variables = false\n"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
}

func TestUnitAppPreviewEnvironments_recreateAfterDestroy(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	addr := "lyngbak_app_preview_environments.t"
	first := f.appConfig("app1", "  enabled = true\n  trigger_filter = \"label\"\n  trigger_label = \"preview\"\n  project_id = \"proj1\"\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps:                    []resource.TestStep{{Config: first}},
	})
	if f.config == nil || f.config["enabled"] != false || f.config["trigger_label"] != "preview" {
		t.Fatalf("config after destroy = %v", f.config)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.appConfig("app1", "  enabled = true\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestCheckResourceAttr(addr, "trigger_filter", "label"),
					resource.TestCheckNoResourceAttr(addr, "trigger_label"),
					resource.TestCheckNoResourceAttr(addr, "project_id"),
				),
			},
		},
	})
}

func TestUnitAppPreviewEnvironments_commentWithStoredEveryBranch(t *testing.T) {
	f := newFakePreviewAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.appConfig("app1", "  trigger_mode = \"every_branch\"\n")},
			{Config: f.appConfig("app1", "  comment_on_github = true\n"), ExpectError: regexp.MustCompile(`forced off`)},
		},
	})
}
