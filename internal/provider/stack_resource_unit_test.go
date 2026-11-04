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
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type fakeStackAPI struct {
	mu           sync.Mutex
	stack        map[string]any
	config       map[string]any
	createReq    map[string]any
	updateReqs   []map[string]any
	deploymentRq []map[string]any
	deployReqs   int
	deployments  []map[string]any
	failDeploy   int
	lag          bool
	stackDeletes int
	deleting     bool
	server       *httptest.Server
}

func newFakeStackAPI() *fakeStackAPI {
	f := &fakeStackAPI{}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeStackAPI) write(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeStackAPI) view() map[string]any {
	out := map[string]any{}
	for k, v := range f.stack {
		out[k] = v
	}
	cfg := map[string]any{}
	for k, v := range f.config {
		cfg[k] = v
	}
	out["deployment_config"] = cfg
	return out
}

func (f *fakeStackAPI) addDeployment() {
	n := len(f.deployments) + 1
	state := "building"
	f.deployments = append(f.deployments, map[string]any{
		"uuid": fmt.Sprintf("dep%d", n), "state": state, "validation_errors": nil,
		"created_at": time.Unix(int64(1700000000+n), 0).UTC().Format(time.RFC3339),
	})
}

func (f *fakeStackAPI) settle() {
	if len(f.deployments) == 0 {
		return
	}
	last := f.deployments[len(f.deployments)-1]
	if last["state"] != "building" {
		return
	}
	if f.failDeploy == len(f.deployments) {
		last["state"] = "failed"
		last["validation_errors"] = []string{"service web exited with code 1"}
		f.stack["state"] = "failed"
		return
	}
	last["state"] = "succeeded"
	f.stack["state"] = "running"
}

func (f *fakeStackAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const prefix = "/api/v1/stacks"
	notFound := func() {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Stack not found"}`)
	}
	switch {
	case r.URL.Path == prefix && r.Method == http.MethodPost:
		f.createReq = map[string]any{}
		f.deleting = false
		f.deployments = nil
		_ = json.NewDecoder(r.Body).Decode(&f.createReq)
		url := f.createReq["repository_url"].(string)
		url = strings.TrimSuffix(strings.TrimSuffix(url, "/"), ".git") + ".git"
		compose := "."
		if v, ok := f.createReq["compose_path"]; ok {
			compose = v.(string)
		}
		label := "compose-project"
		if v, ok := f.createReq["label"]; ok {
			label = v.(string)
		}
		f.config = map[string]any{
			"type": "public_git", "repository": nil, "repository_url": url, "branch": f.createReq["branch"],
			"auto_deploy_enabled": nil, "credential_id": nil,
		}
		if v, ok := f.createReq["credential_id"]; ok {
			f.config["type"] = "github"
			f.config["credential_id"] = v
			f.config["repository_url"] = strings.TrimSuffix(url, ".git")
			f.config["auto_deploy_enabled"] = false
		}
		f.stack = map[string]any{
			"uuid": "stack1", "name": "repo-1a2b", "label": label, "state": "deploying",
			"project_id": f.createReq["project_id"], "compose_path": compose,
			"miget":    map[string]any{"uuid": f.createReq["resource_id"]},
			"services": []map[string]any{{"compose_service_name": "web", "status": "running"}, {"compose_service_name": "db", "status": "running"}},
		}
		f.addDeployment()
		f.write(w, f.view())
	case r.URL.Path == prefix+"/stack1" && f.stack != nil:
		switch r.Method {
		case http.MethodDelete:
			f.deleting = true
			f.stackDeletes++
			w.WriteHeader(http.StatusNoContent)
		case http.MethodPut:
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.updateReqs = append(f.updateReqs, in)
			for _, k := range []string{"label", "compose_path", "project_id"} {
				if v, ok := in[k]; ok {
					f.stack[k] = v
				}
			}
			f.write(w, f.view())
		default:
			if f.deleting {
				f.stack = nil
				notFound()
				return
			}
			f.write(w, f.view())
		}
	case r.URL.Path == prefix+"/stack1/deployment" && r.Method == http.MethodPut && f.stack != nil:
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.deploymentRq = append(f.deploymentRq, in)
		for k, v := range in {
			if k == "repository" {
				f.config["repository_url"] = "https://github.com/" + v.(string)
				continue
			}
			f.config[k] = v
		}
		f.write(w, f.view())
	case r.URL.Path == prefix+"/stack1/deploy" && r.Method == http.MethodPost && f.stack != nil:
		f.deployReqs++
		f.addDeployment()
		f.stack["state"] = "deploying"
		w.WriteHeader(http.StatusCreated)
		f.write(w, map[string]any{"message": "Stack deploy started."})
	case r.URL.Path == prefix+"/stack1/deployments" && r.Method == http.MethodGet && f.stack != nil:
		out := make([]map[string]any, len(f.deployments))
		for i, d := range f.deployments {
			c := map[string]any{}
			for k, v := range d {
				c[k] = v
			}
			out[i] = c
		}
		if f.lag {
			f.lag = false
		} else {
			f.settle()
		}
		f.write(w, out)
	default:
		notFound()
	}
}

func (f *fakeStackAPI) provider() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}
`, f.server.URL)
}

func (f *fakeStackAPI) stackConfig(extra string) string {
	return f.provider() + fmt.Sprintf(`
resource "lyngbak_stack" "t" {
  repository_url = "https://github.com/o/r"
  branch         = "main"
  resource_id    = "res1"
  project_id     = "proj1"
%s
}
`, extra)
}

func TestUnitStack_lifecycle(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	addr := "lyngbak_stack.t"
	base := "  compose_path = \"deploy\"\n  env_var_overrides = { web = { TOKEN = \"s3cret\" } }\n"
	cfg := f.stackConfig(base)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "env_var_overrides")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "stack1"),
					resource.TestCheckResourceAttr(addr, "name", "repo-1a2b"),
					resource.TestCheckResourceAttr(addr, "label", "compose-project"),
					resource.TestCheckResourceAttr(addr, "repository_url", "https://github.com/o/r"),
					resource.TestCheckResourceAttr(addr, "resource_id", "res1"),
					resource.TestCheckResourceAttr(addr, "compose_path", "deploy"),
					resource.TestCheckResourceAttr(addr, "state", "running"),
					resource.TestCheckResourceAttr(addr, "deploy_on_source_change", "true"),
					resource.TestCheckResourceAttr(addr, "services.#", "2"),
					resource.TestCheckResourceAttr(addr, "services.0.name", "db"),
					resource.TestCheckResourceAttr(addr, "services.1.state", "running"),
					resource.TestCheckNoResourceAttr(addr, "credential_id"),
					resource.TestCheckNoResourceAttr(addr, "auto_deploy_enabled"),
					func(_ *terraform.State) error {
						overrides, _ := f.createReq["env_var_overrides"].(map[string]any)
						if overrides["web"].(map[string]any)["TOKEN"] != "s3cret" {
							return fmt.Errorf("env_var_overrides = %v", f.createReq["env_var_overrides"])
						}
						if f.createReq["resource_id"] != "res1" || f.createReq["project_id"] != "proj1" || f.createReq["compose_path"] != "deploy" {
							return fmt.Errorf("create request = %v", f.createReq)
						}
						if _, ok := f.createReq["name"]; ok {
							return fmt.Errorf("name sent: %v", f.createReq)
						}
						return nil
					},
				),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: strings.Replace(cfg, `"https://github.com/o/r"`, `"https://github.com/o/r.git"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: func(_ *terraform.State) error {
					if f.stackDeletes != 0 || f.deployReqs != 0 || len(f.updateReqs) != 0 || len(f.deploymentRq) != 0 {
						return fmt.Errorf("textual url change reached the API: deletes=%d deploys=%d updates=%v deployment=%v", f.stackDeletes, f.deployReqs, f.updateReqs, f.deploymentRq)
					}
					return nil
				},
			},
			{
				Config: f.stackConfig(base + "  label = \"Renamed\"\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "label", "Renamed"),
					func(_ *terraform.State) error {
						if len(f.updateReqs) != 1 || f.updateReqs[0]["label"] != "Renamed" || len(f.updateReqs[0]) != 1 {
							return fmt.Errorf("update requests = %v", f.updateReqs)
						}
						if f.deployReqs != 0 {
							return fmt.Errorf("label change deployed")
						}
						return nil
					},
				),
			},
			{
				Config: strings.Replace(f.stackConfig(base+"  label = \"Renamed\"\n"), `"main"`, `"dev"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "branch", "dev"),
					func(_ *terraform.State) error {
						if len(f.deploymentRq) != 1 || f.deploymentRq[0]["branch"] != "dev" || len(f.deploymentRq[0]) != 1 {
							return fmt.Errorf("deployment requests = %v", f.deploymentRq)
						}
						if f.deployReqs != 1 || len(f.deployments) != 2 || f.deployments[1]["state"] != "succeeded" {
							return fmt.Errorf("deploys = %d, deployments = %v", f.deployReqs, f.deployments)
						}
						return nil
					},
				),
			},
			{
				Config:      strings.Replace(strings.Replace(f.stackConfig(base+"  label = \"Renamed\"\n"), `"main"`, `"dev"`, 1), "s3cret", "other", 1),
				ExpectError: regexp.MustCompile(`env_var_overrides cannot change after create`),
			},
			{
				Config: strings.Replace(strings.Replace(strings.Replace(f.stackConfig(base+"  label = \"Renamed\"\n"), `"main"`, `"dev"`, 1), "s3cret", "other", 1), `o/r"`, `o/other"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "repository_url", "https://github.com/o/other"),
			},
		},
	})
}

func TestUnitStack_overridesAddedAfterCreate(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	cfg := f.stackConfig("")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				Config:      f.stackConfig("  env_var_overrides = { web = { TOKEN = \"x\" } }\n"),
				ExpectError: regexp.MustCompile(`env_var_overrides cannot change after create`),
			},
		},
	})
}

func TestUnitStack_overridesAdoptedAfterImport(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	addr := "lyngbak_stack.t"
	cfg := f.stackConfig("")
	withOverrides := f.stackConfig("  env_var_overrides = { web = { TOKEN = \"x\" } }\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					body := `{"repository_url":"https://github.com/o/r","branch":"main","resource_id":"res1","project_id":"proj1"}`
					resp, err := http.Post(f.server.URL+"/api/v1/stacks", "application/json", strings.NewReader(body))
					if err != nil {
						t.Fatal(err)
					}
					_ = resp.Body.Close()
				},
				Config: cfg, ResourceName: addr, ImportState: true, ImportStateId: "stack1", ImportStatePersist: true,
			},
			{
				Config: withOverrides,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "env_var_overrides.web.TOKEN", "x"),
			},
		},
	})
}

func TestUnitStack_overridesUnknownElement(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	cfg := f.stackConfig("  env_var_overrides = { web = { TOKEN = \"x\" } }\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				Config:             f.stackConfig("  env_var_overrides = { web = { TOKEN = terraform_data.k.output } }\n") + "\nresource \"terraform_data\" \"k\" {\n  input = \"y\"\n}\n",
			},
		},
	})
}

func TestUnitStack_noDeployOnSourceChange(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	addr := "lyngbak_stack.t"
	cfg := f.stackConfig("  deploy_on_source_change = false\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.TestCheckResourceAttr(addr, "compose_path", ".")},
			{
				Config: strings.Replace(cfg, `"main"`, `"dev"`, 1),
				Check: func(_ *terraform.State) error {
					if f.deployReqs != 0 || len(f.deploymentRq) != 1 {
						return fmt.Errorf("deploys = %d, deployment requests = %v", f.deployReqs, f.deploymentRq)
					}
					return nil
				},
			},
		},
	})
}

func TestUnitStack_credentialRepositoryInPlace(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	addr := "lyngbak_stack.t"
	cfg := f.stackConfig("  credential_id = \"cred1\"\n  auto_deploy_enabled = false\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "credential_id", "cred1"),
					resource.TestCheckResourceAttr(addr, "auto_deploy_enabled", "false"),
					resource.TestCheckResourceAttr(addr, "repository_url", "https://github.com/o/r"),
				),
			},
			{
				Config: strings.Replace(strings.Replace(cfg, `o/r"`, `o/moved"`, 1), "auto_deploy_enabled = false", "auto_deploy_enabled = true", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "repository_url", "https://github.com/o/moved"),
					resource.TestCheckResourceAttr(addr, "auto_deploy_enabled", "true"),
					func(_ *terraform.State) error {
						if f.stackDeletes != 0 || f.deployReqs != 1 {
							return fmt.Errorf("deletes = %d, deploys = %d", f.stackDeletes, f.deployReqs)
						}
						if len(f.deploymentRq) != 1 || f.deploymentRq[0]["repository"] != "o/moved" || f.deploymentRq[0]["auto_deploy_enabled"] != true {
							return fmt.Errorf("deployment requests = %v", f.deploymentRq)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestUnitStack_failedFirstDeployment(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	f.failDeploy = 1
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      f.stackConfig(""),
				ExpectError: regexp.MustCompile(`Stack deployment failed[\s\S]*is failed, not succeeded[\s\S]*exited with code 1`),
			},
		},
	})
}

func TestUnitStack_failedRedeploy(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	f.failDeploy = 2
	cfg := f.stackConfig("")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				Config:      strings.Replace(cfg, `"main"`, `"dev"`, 1),
				ExpectError: regexp.MustCompile(`Stack deployment failed`),
			},
		},
	})
}

func TestUnitStack_waitsPastLaggingListing(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	f.lag = true
	addr := "lyngbak_stack.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.stackConfig(""), Check: resource.TestCheckResourceAttr(addr, "state", "running")},
		},
	})
}

func TestUnitStack_invalidConfig(t *testing.T) {
	f := newFakeStackAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      strings.Replace(f.stackConfig(""), "https://github.com/o/r", "http://github.com/o/r", 1),
				ExpectError: regexp.MustCompile(`Invalid repository URL`),
			},
			{
				Config:      strings.Replace(f.stackConfig(""), "https://github.com/o/r", "https://user:pw@github.com/o/r", 1),
				ExpectError: regexp.MustCompile(`Invalid repository URL`),
			},
			{
				Config:      f.stackConfig("  auto_deploy_enabled = true\n"),
				ExpectError: regexp.MustCompile(`auto_deploy_enabled requires credential_id`),
			},
		},
	})
}
