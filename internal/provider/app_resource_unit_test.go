package provider_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type appFake struct {
	mu            sync.Mutex
	states        []string
	state         string
	post          map[string]any
	actions       []string
	stateAtAction []string
	ignoreState   bool
	security      []map[string]any
	deleted       bool
	method        string
	deployCfg     map[string]any
	deployPuts    []map[string]any
	deploys       int
	server        *httptest.Server
}

const appFakeAccountKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAccountKeyInjectedByTheServer0000000000 account"

func newAppFake(states ...string) *appFake {
	f := &appFake{states: states, state: "pending"}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *appFake) body() string {
	out := map[string]any{
		"uuid": "a1", "name": "web-ab12c", "service_name": "web", "label": "Web", "state": f.state,
		"project_id": "p1", "resource_id": "r1", "builder": "auto", "ram_size": 128, "cpu_size": 0.1,
		"allow_connections": len(f.security) > 0, "region": map[string]any{"code": "eu-east-1"},
		"deployment_method": f.method,
	}
	if f.deployCfg != nil {
		cfg := map[string]any{"type": f.method}
		for k, v := range f.deployCfg {
			cfg[k] = v
		}
		out["deployment_config"] = cfg
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (f *appFake) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/api/v1/apps" && r.Method == http.MethodPost:
		json.NewDecoder(r.Body).Decode(&f.post)
		f.method, _ = f.post["deployment_method"].(string)
		f.deployCfg, _ = f.post["deployment_config"].(map[string]any)
		if f.method == "kamal" {
			keys, _ := f.deployCfg["ssh_keys"].([]any)
			f.deployCfg["ssh_keys"] = append(keys, appFakeAccountKey)
		}
		fmt.Fprint(w, f.body())
	case r.URL.Path == "/api/v1/apps/a1" && r.Method == http.MethodGet:
		if f.deleted {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
			return
		}
		if len(f.states) > 0 {
			f.state, f.states = f.states[0], f.states[1:]
		}
		fmt.Fprint(w, f.body())
	case r.URL.Path == "/api/v1/apps/a1/state" && r.Method == http.MethodPatch:
		var in struct {
			State string `json:"state"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		f.actions = append(f.actions, in.State)
		f.stateAtAction = append(f.stateAtAction, f.state)
		switch {
		case f.ignoreState:
		case in.State == "schedule_stop":
			f.state = "stop_scheduled"
		default:
			f.state = "start_scheduled"
		}
		fmt.Fprint(w, `{"message":"ok"}`)
	case r.URL.Path == "/api/v1/apps/a1/security" && r.Method == http.MethodPut:
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.security = append(f.security, in)
		fmt.Fprint(w, `{"message":"ok"}`)
	case r.URL.Path == "/api/v1/apps/a1/deployment" && r.Method == http.MethodPut:
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.deployPuts = append(f.deployPuts, in)
		attrs, _ := in["deployment_config_attributes"].(map[string]any)
		if in["deployment_method"] != f.method {
			f.method, _ = in["deployment_method"].(string)
			f.deployCfg = map[string]any{}
		}
		for k, v := range attrs {
			f.deployCfg[k] = v
		}
		if f.method == "container_registry" && f.deployCfg["tag"] == nil {
			f.deployCfg["tag"] = "latest"
		}
		fmt.Fprint(w, f.body())
	case r.URL.Path == "/api/v1/apps/a1/deploy" && r.Method == http.MethodPost:
		f.deploys++
		f.states = []string{"deploying", "started"}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"message":"ok"}`)
	case r.URL.Path == "/api/v1/apps/a1" && r.Method == http.MethodDelete:
		f.deleted = true
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
}

func (f *appFake) config(extra string) string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}

resource "lyngbak_app" "t" {
  service_name = "web"
  label        = "Web"
  project_id   = "p1"
  resource_id  = "r1"
  ram_size     = 128
  cpu_size     = 0.1
%s
  timeouts {
    create = "30s"
    update = "30s"
  }
}
`, f.server.URL, extra)
}

func (f *appFake) checkDeleted(*terraform.State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.deleted {
		return fmt.Errorf("app was not deleted")
	}
	return nil
}

func (f *appFake) deployCount(want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.deploys != want {
			return fmt.Errorf("expected %d deploys, got %d", want, f.deploys)
		}
		return nil
	}
}

func TestUnitApp_waitForRunning(t *testing.T) {
	f := newAppFake("pending", "assigned")
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{{
			Config: f.config("  wait_for_running = true\n" + `  deployment = { method = "parent_image", parent_app_id = "a0" }`),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("lyngbak_app.t", "state", "started"),
				resource.TestCheckResourceAttr("lyngbak_app.t", "running", "true"),
				f.deployCount(1),
				func(*terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					if len(f.actions) != 0 || len(f.security) != 0 {
						return fmt.Errorf("unexpected calls: state %v, security %v", f.actions, f.security)
					}
					if f.post["deployment_method"] != "parent_image" || f.post["name"] != "web" {
						return fmt.Errorf("unexpected create body %v", f.post)
					}
					return nil
				},
			),
		}},
	})
}

func TestUnitApp_createDeploys(t *testing.T) {
	cases := []struct {
		name    string
		states  []string
		extra   string
		deploys int
		state   string
	}{
		{"container_registry", []string{"pending", "deploying", "started"}, `  deployment = { method = "container_registry", image_url = "docker.io/library/nginx" }`, 0, "started"},
		{"no_block", []string{"pending", "assigned"}, "", 0, "assigned"},
		{"git_push", []string{"pending", "assigned"}, `  deployment = { method = "git_push" }`, 0, "assigned"},
		{"kamal", []string{"pending", "assigned"}, `  deployment = { method = "kamal" }`, 0, "assigned"},
		{"parent_image_no_deploy", []string{"pending", "assigned"}, "  deploy_on_source_change = false\n" + `  deployment = { method = "parent_image", parent_app_id = "a0" }`, 0, "assigned"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAppFake(tc.states...)
			defer f.server.Close()
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories,
				CheckDestroy:             f.checkDeleted,
				Steps: []resource.TestStep{{
					Config: f.config("  wait_for_running = true\n" + tc.extra),
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr("lyngbak_app.t", "state", tc.state),
						f.deployCount(tc.deploys),
					),
				}},
			})
		})
	}
}

func TestUnitApp_updateWaitSkipsUndeployedApp(t *testing.T) {
	f := newAppFake("pending", "assigned")
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{
			{Config: f.config("")},
			{
				Config: f.config("  wait_for_running = true"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("lyngbak_app.t", "state", "assigned"),
					f.deployCount(0),
				),
			},
		},
	})
}

func TestUnitApp_updateWaitsForTriggeredDeploy(t *testing.T) {
	f := newAppFake("pending", "assigned")
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{
			{Config: f.config(`  deployment = { method = "container_registry", image_url = "docker.io/library/nginx", tag = "1" }`)},
			{
				Config: f.config("  wait_for_running = true\n" + `  deployment = { method = "container_registry", image_url = "docker.io/library/nginx", tag = "2" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("lyngbak_app.t", "state", "started"),
					f.deployCount(1),
				),
			},
		},
	})
}

func TestUnitApp_kamalCreateDropsInjectedKeys(t *testing.T) {
	f := newAppFake("assigned")
	defer f.server.Close()
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPlannedKey000000000000000000000000000000 planned"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{{
			Config: f.config(fmt.Sprintf(`  deployment = { method = "kamal", ssh_keys = [%q] }`, key)),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("lyngbak_app.t", "deployment.ssh_keys.#", "1"),
				resource.TestCheckResourceAttr("lyngbak_app.t", "deployment.ssh_keys.0", key),
				f.deployCount(0),
				func(*terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					if keys, _ := f.deployCfg["ssh_keys"].([]any); len(keys) != 1 || keys[0] != key {
						return fmt.Errorf("server keeps keys %v", f.deployCfg["ssh_keys"])
					}
					return nil
				},
			),
		}},
	})
}

func TestUnitApp_createStopped(t *testing.T) {
	f := newAppFake("assigned")
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{{
			Config: f.config("  running           = false\n  allow_connections = true\n  wait_for_running  = true"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("lyngbak_app.t", "state", "stop_scheduled"),
				resource.TestCheckResourceAttr("lyngbak_app.t", "running", "false"),
				resource.TestCheckResourceAttr("lyngbak_app.t", "allow_connections", "true"),
				func(*terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					if len(f.actions) != 1 || f.actions[0] != "schedule_stop" {
						return fmt.Errorf("expected one schedule_stop, got %v", f.actions)
					}
					if len(f.security) != 1 || f.security[0]["allow_connections"] != true {
						return fmt.Errorf("expected one security update, got %v", f.security)
					}
					return nil
				},
			),
		}},
	})
}

func TestUnitApp_failedCreate(t *testing.T) {
	f := newAppFake("failed")
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{{
			Config:      f.config(""),
			ExpectError: regexp.MustCompile(`entered state "failed"`),
		}},
	})
}

func TestUnitApp_stopIgnoredFails(t *testing.T) {
	f := newAppFake("assigned")
	f.ignoreState = true
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{{
			Config:      f.config("  running = false"),
			ExpectError: regexp.MustCompile(`(?s)schedule_stop.*state "assigned"`),
		}},
	})
}

func TestUnitApp_stopWaitsForDeploy(t *testing.T) {
	f := newAppFake("deploying", "deploying", "deploying", "assigned")
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{{
			Config: f.config("  running = false"),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("lyngbak_app.t", "running", "false"),
				func(*terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					if len(f.stateAtAction) != 1 || f.stateAtAction[0] != "assigned" {
						return fmt.Errorf("expected one stop issued in state assigned, got %v", f.stateAtAction)
					}
					return nil
				},
			),
		}},
	})
}

func TestUnitApp_deploymentMethodSwitch(t *testing.T) {
	f := newAppFake("assigned")
	defer f.server.Close()
	calls := func(puts, deploys int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.deployPuts) != puts || f.deploys != deploys {
				return fmt.Errorf("expected %d deployment updates and %d deploys, got %d and %d", puts, deploys, len(f.deployPuts), f.deploys)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{
			{
				Config: f.config(`  deployment = { method = "container_registry", image_url = "docker.io/library/nginx", tag = "1" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					calls(0, 0),
					resource.TestCheckResourceAttr("lyngbak_app.t", "deployment.tag", "1"),
					resource.TestCheckNoResourceAttr("lyngbak_app.t", "deployment.branch"),
					func(*terraform.State) error {
						cfg, _ := f.post["deployment_config"].(map[string]any)
						if f.post["deployment_method"] != "container_registry" || cfg["image_url"] != "docker.io/library/nginx" {
							return fmt.Errorf("unexpected create body %v", f.post)
						}
						return nil
					},
				),
			},
			{
				Config: f.config(`  deployment = { method = "public_git", repository_url = "https://example.com/r.git" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					calls(1, 1),
					resource.TestCheckNoResourceAttr("lyngbak_app.t", "deployment.image_url"),
					resource.TestCheckNoResourceAttr("lyngbak_app.t", "deployment.tag"),
					func(*terraform.State) error {
						attrs, _ := f.deployPuts[0]["deployment_config_attributes"].(map[string]any)
						if _, ok := attrs["image_url"]; ok || attrs["repository_url"] != "https://example.com/r.git" {
							return fmt.Errorf("unexpected deployment update %v", f.deployPuts[0])
						}
						return nil
					},
				),
			},
			{
				Config: f.config("  deploy_on_source_change = false\n" + `  deployment = { method = "public_git", repository_url = "https://example.com/r.git", branch = "dev" }`),
				Check:  calls(2, 1),
			},
		},
	})
}

func TestUnitApp_addDeploymentBlock(t *testing.T) {
	f := newAppFake("assigned")
	defer f.server.Close()
	calls := func(puts, deploys int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.deployPuts) != puts || f.deploys != deploys {
				return fmt.Errorf("expected %d deployment updates and %d deploys, got %d and %d", puts, deploys, len(f.deployPuts), f.deploys)
			}
			return nil
		}
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             f.checkDeleted,
		Steps: []resource.TestStep{
			{
				Config: f.config(""),
				Check:  resource.TestCheckNoResourceAttr("lyngbak_app.t", "deployment.method"),
			},
			{
				Config: f.config(`  deployment = { method = "container_registry", image_url = "docker.io/library/nginx" }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					calls(1, 1),
					resource.TestCheckResourceAttr("lyngbak_app.t", "deployment.tag", "latest"),
				),
			},
			{
				Config: f.config(`  deployment = { method = "container_registry", image_url = "docker.io/library/nginx", command = ["nginx"] }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					calls(2, 1),
					resource.TestCheckResourceAttr("lyngbak_app.t", "deployment.command.0", "nginx"),
				),
			},
		},
	})
}
