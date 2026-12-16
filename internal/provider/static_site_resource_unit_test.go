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

type fakeStaticAPI struct {
	mu            sync.Mutex
	site          map[string]any
	config        map[string]any
	createRequest map[string]any
	deploymentReq []map[string]any
	deploys       int
	failFirst     bool
	failRebuild   bool
	lagListings   int
	vars          map[string]string
	varCalls      []string
	deployments   []map[string]any
	siteDeletes   int
	deleting      bool
	domains       []map[string]any
	domainSeq     int
	domainsAtEdge map[string]string
	server        *httptest.Server
}

func newFakeStaticAPI() *fakeStaticAPI {
	f := &fakeStaticAPI{}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeStaticAPI) write(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeStaticAPI) view() map[string]any {
	out := map[string]any{}
	for k, v := range f.site {
		out[k] = v
	}
	cfg := map[string]any{}
	for k, v := range f.config {
		cfg[k] = v
	}
	out["deployment_config"] = cfg
	return out
}

func (f *fakeStaticAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const prefix = "/api/v1/static"
	notFound := func() {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Static site not found"}`)
	}
	switch {
	case r.URL.Path == prefix && r.Method == http.MethodPost:
		f.createRequest = map[string]any{}
		f.deleting = false
		f.vars = map[string]string{}
		f.deployments = nil
		_ = json.NewDecoder(r.Body).Decode(&f.createRequest)
		initial, _ := f.createRequest["app_vars_attributes"].([]any)
		for _, v := range initial {
			m := v.(map[string]any)
			f.vars[m["key"].(string)] = m["value"].(string)
		}
		in := f.createRequest["deployment_config"].(map[string]any)
		source := in["source_type"].(string)
		f.config = map[string]any{
			"source_type": source, "generator": "auto", "build_command": nil, "output_dir": nil, "project_path": nil,
			"spa_mode": false, "repository": nil, "branch": nil, "auto_deploy_enabled": false, "auto_deploy_branch": nil,
			"credential_id": nil, "bucket_name": nil, "git_ssh_url": nil, "sftp_username": nil, "sftp_endpoint": nil,
		}
		for _, k := range []string{"generator", "build_command", "output_dir", "project_path", "spa_mode", "repository", "credential_id", "auto_deploy_enabled"} {
			if v, ok := in[k]; ok {
				f.config[k] = v
			}
		}
		if source == "github" {
			f.config["branch"] = "main"
			if v, ok := in["branch"]; ok {
				f.config["branch"] = v
			}
			if f.config["auto_deploy_enabled"] == true {
				f.config["auto_deploy_branch"] = f.config["branch"]
				if v, ok := in["auto_deploy_branch"]; ok {
					f.config["auto_deploy_branch"] = v
				}
			}
		}
		f.config["sftp_username"] = f.createRequest["name"]
		if source == "sftp" {
			f.config["sftp_endpoint"] = fmt.Sprintf("%s@ssh.example.test", f.createRequest["name"])
		}
		region := "eu-east-1"
		if v, ok := f.createRequest["region"]; ok {
			region = v.(string)
		}
		f.site = map[string]any{
			"uuid": "site1", "name": f.createRequest["name"], "label": f.createRequest["label"], "state": "pending",
			"url": fmt.Sprintf("https://%s.static.example.test", f.createRequest["name"]), "region": region, "project_id": f.createRequest["project_id"],
		}
		f.write(w, f.view())
	case r.URL.Path == prefix+"/site1" && f.site != nil:
		switch r.Method {
		case http.MethodDelete:
			f.deleting = true
			f.siteDeletes++
			f.write(w, map[string]any{"message": "ok"})
		case http.MethodPut:
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			for _, k := range []string{"label", "project_id"} {
				if v, ok := in[k]; ok {
					f.site[k] = v
				}
			}
			f.write(w, f.view())
		default:
			if f.deleting {
				f.site = nil
				notFound()
				return
			}
			switch f.site["state"] {
			case "pending":
				f.site["state"] = "assigned"
				f.config["bucket_name"] = "bucket-" + f.site["name"].(string)
				if f.config["source_type"] == "git_push" {
					f.config["git_ssh_url"] = "git@ssh.example.test:ws/site.git"
				}
			case "deploying":
				last := f.deployments[len(f.deployments)-1]
				first := len(f.deployments) == 1
				switch {
				case f.failFirst && first:
					f.site["state"] = "failed"
					last["state"] = "failed"
				case f.failRebuild && !first:
					f.site["state"] = "running"
					last["state"] = "failed"
				default:
					f.site["state"] = "running"
					last["state"] = "completed"
				}
			}
			f.write(w, f.view())
		}
	case r.URL.Path == prefix+"/site1/deployment" && r.Method == http.MethodPut && f.site != nil:
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.deploymentReq = append(f.deploymentReq, in)
		for k, v := range in {
			f.config[k] = v
		}
		if f.config["source_type"] == "github" {
			if f.config["auto_deploy_enabled"] != true {
				f.config["auto_deploy_branch"] = nil
			} else if f.config["auto_deploy_branch"] == nil {
				f.config["auto_deploy_branch"] = f.config["branch"]
			}
		}
		f.write(w, f.view())
	case r.URL.Path == prefix+"/site1/deployments" && r.Method == http.MethodPost && f.site != nil:
		f.deploys++
		f.site["state"] = "deploying"
		f.deployments = append(f.deployments, map[string]any{"uuid": fmt.Sprintf("dep%d", f.deploys), "state": "running", "created_at": time.Unix(int64(1700000000+f.deploys), 0).UTC().Format(time.RFC3339)})
		f.write(w, map[string]any{"message": "Deployment started"})
	case r.URL.Path == prefix+"/site1/deployments" && r.Method == http.MethodGet && f.site != nil:
		if f.lagListings > 0 && len(f.deployments) > 0 {
			f.lagListings--
			lagged := append([]map[string]any{}, f.deployments...)
			lagged[len(lagged)-1] = map[string]any{"uuid": "lag", "state": "running", "created_at": f.deployments[len(f.deployments)-1]["created_at"]}
			f.write(w, lagged)
			return
		}
		f.write(w, f.deployments)
	case r.URL.Path == "/api/v1/apps/site1/vars" && f.site != nil:
		f.handleVars(w, r)
	case r.URL.Path == prefix+"/site1/domains" && f.site != nil:
		f.handleDomains(w, r)
	case strings.HasPrefix(r.URL.Path, prefix+"/site1/domains/") && f.site != nil:
		f.handleDomain(w, r, strings.TrimPrefix(r.URL.Path, prefix+"/site1/domains/"))
	default:
		notFound()
	}
}

func (f *fakeStaticAPI) handleVars(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out := []map[string]any{}
		for k, v := range f.vars {
			out = append(out, map[string]any{"id": 1, "key": k, "value": v})
		}
		f.write(w, out)
	case http.MethodDelete:
		k := r.URL.Query().Get("key")
		f.varCalls = append(f.varCalls, "delete "+k)
		delete(f.vars, k)
		w.WriteHeader(http.StatusNoContent)
	default:
		var in struct{ Key, Value string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.varCalls = append(f.varCalls, strings.ToLower(r.Method)+" "+in.Key)
		f.vars[in.Key] = in.Value
		w.WriteHeader(http.StatusNoContent)
	}
}

func (f *fakeStaticAPI) domainBody(d map[string]any) map[string]any {
	return map[string]any{
		"uuid": d["uuid"], "name": d["name"], "verification_status": "pending", "verification_token": "tok",
		"dns_target": "", "created_at": d["created_at"],
	}
}

func (f *fakeStaticAPI) handleDomains(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out := []map[string]any{}
		for _, d := range f.domains {
			out = append(out, f.domainBody(d))
		}
		f.write(w, out)
	case http.MethodPost:
		var in struct {
			Domain struct {
				Name string `json:"name"`
			} `json:"domain"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		for _, d := range f.domains {
			if d["name"] == in.Domain.Name {
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"error":"Name has already been taken"}`)
				return
			}
		}
		f.add(in.Domain.Name)
		if strings.HasPrefix(in.Domain.Name, "www.") {
			f.add(strings.TrimPrefix(in.Domain.Name, "www."))
		} else if strings.Count(in.Domain.Name, ".") == 1 {
			f.add("www." + in.Domain.Name)
		}
		f.write(w, f.domainBody(f.domains[len(f.domains)-1-f.pairExtra(in.Domain.Name)]))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeStaticAPI) pairExtra(name string) int {
	if strings.HasPrefix(name, "www.") || strings.Count(name, ".") == 1 {
		return 1
	}
	return 0
}

func (f *fakeStaticAPI) add(name string) {
	f.domainSeq++
	f.domains = append(f.domains, map[string]any{
		"uuid": fmt.Sprintf("d%d", f.domainSeq), "name": name, "created_at": time.Now().UTC().Format(time.RFC3339),
	})
}

func (f *fakeStaticAPI) handleDomain(w http.ResponseWriter, r *http.Request, id string) {
	for i, d := range f.domains {
		if d["uuid"] != id {
			continue
		}
		switch r.Method {
		case http.MethodDelete:
			f.domains = append(f.domains[:i], f.domains[i+1:]...)
			f.write(w, map[string]any{"message": "ok"})
		case http.MethodPut:
			var in struct {
				Domain struct {
					Name string `json:"name"`
				} `json:"domain"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in.Domain.Name != d["name"] {
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"error":"Name cannot be changed. Add the new domain, then delete this one."}`)
				return
			}
			f.write(w, f.domainBody(d))
		default:
			f.write(w, f.domainBody(d))
		}
		return
	}
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprint(w, `{"error":"Domain not found"}`)
}

func (f *fakeStaticAPI) provider() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}
`, f.server.URL)
}

func (f *fakeStaticAPI) siteConfig(label, deployment string) string {
	return f.provider() + fmt.Sprintf(`
resource "lyngbak_static_site" "t" {
  name       = "docs"
  label      = %q
  project_id = "proj1"
  deployment = {
%s
  }
}
`, label, deployment)
}

func TestUnitStaticSite_zip(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	addr := "lyngbak_static_site.t"
	cfg := f.siteConfig("Docs", `    source_type = "zip"`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "site1"),
					resource.TestCheckResourceAttr(addr, "name", "docs"),
					resource.TestCheckResourceAttr(addr, "state", "assigned"),
					resource.TestCheckResourceAttr(addr, "region", "eu-east-1"),
					resource.TestCheckResourceAttr(addr, "url", "https://docs.static.example.test"),
					resource.TestCheckResourceAttr(addr, "deployment.source_type", "zip"),
					resource.TestCheckResourceAttr(addr, "deployment.generator", "auto"),
					resource.TestCheckResourceAttr(addr, "deployment.spa_mode", "false"),
					resource.TestCheckResourceAttr(addr, "deployment.auto_deploy_enabled", "false"),
					resource.TestCheckNoResourceAttr(addr, "deployment.repository"),
					resource.TestCheckResourceAttr(addr, "bucket_name", "bucket-docs"),
					resource.TestCheckNoResourceAttr(addr, "git_ssh_url"),
					func(_ *terraform.State) error {
						if f.deploys != 0 {
							return fmt.Errorf("zip site triggered %d builds", f.deploys)
						}
						return nil
					},
				),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: f.siteConfig("Docs v2", "    source_type = \"zip\"\n    spa_mode    = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "label", "Docs v2"),
					resource.TestCheckResourceAttr(addr, "deployment.spa_mode", "true"),
					func(_ *terraform.State) error {
						if len(f.deploymentReq) != 1 || f.deploymentReq[0]["spa_mode"] != true || len(f.deploymentReq[0]) != 1 {
							return fmt.Errorf("deployment patch = %v", f.deploymentReq)
						}
						if f.deploys != 0 {
							return fmt.Errorf("routing change triggered a build")
						}
						return nil
					},
				),
			},
			{
				Config: f.siteConfig("Docs v2", "    source_type = \"sftp\""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "deployment.source_type", "sftp"),
					resource.TestCheckResourceAttr(addr, "sftp_username", "docs"),
					resource.TestCheckResourceAttr(addr, "sftp_endpoint", "docs@ssh.example.test"),
				),
			},
		},
	})
}

func TestUnitStaticSite_buildEnvAndRegion(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	addr := "lyngbak_static_site.t"
	cfg := f.provider() + `
resource "lyngbak_static_site" "t" {
  name       = "docs"
  label      = "Docs"
  project_id = "proj1"
  region     = "eu-east-1"
  build_env  = { API_URL = "https://api.example.test", MODE = "prod" }
  deployment = { source_type = "git_push", output_dir = "dist" }
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "build_env")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "build_env.MODE", "prod"),
					resource.TestCheckResourceAttr(addr, "deployment.output_dir", "dist"),
					resource.TestCheckResourceAttr(addr, "git_ssh_url", "git@ssh.example.test:ws/site.git"),
					func(_ *terraform.State) error {
						vars, _ := f.createRequest["app_vars_attributes"].([]any)
						if len(vars) != 2 || vars[0].(map[string]any)["key"] != "API_URL" || vars[1].(map[string]any)["value"] != "prod" {
							return fmt.Errorf("app_vars_attributes = %v", f.createRequest["app_vars_attributes"])
						}
						if f.createRequest["region"] != "eu-east-1" {
							return fmt.Errorf("region = %v", f.createRequest["region"])
						}
						return nil
					},
				),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: strings.Replace(strings.Replace(cfg, `MODE = "prod"`, `MODE = "dev"`, 1), `API_URL = "https://api.example.test", `, "", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "build_env.MODE", "dev"),
					resource.TestCheckNoResourceAttr(addr, "build_env.API_URL"),
					func(_ *terraform.State) error {
						if f.siteDeletes != 0 {
							return fmt.Errorf("site was deleted %d times", f.siteDeletes)
						}
						if strings.Join(f.varCalls, ",") != "delete API_URL,put MODE" {
							return fmt.Errorf("var calls = %v", f.varCalls)
						}
						return nil
					},
				),
			},
			{
				PreConfig: func() { f.mu.Lock(); f.vars["MODE"] = "drifted"; f.mu.Unlock() },
				Config:    strings.Replace(strings.Replace(cfg, `MODE = "prod"`, `MODE = "dev"`, 1), `API_URL = "https://api.example.test", `, "", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "build_env.MODE", "dev"),
			},
		},
	})
}

func githubSite(extra string) string {
	return "    source_type = \"github\"\n    repository  = \"acme/docs\"\n" + extra
}

func TestUnitStaticSite_github(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	addr := "lyngbak_static_site.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.siteConfig("Docs", githubSite("    credential_id = \"cred1\"")),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "state", "running"),
					resource.TestCheckResourceAttr(addr, "deployment.branch", "main"),
					resource.TestCheckResourceAttr(addr, "deployment.credential_id", "cred1"),
					resource.TestCheckNoResourceAttr(addr, "deployment.auto_deploy_branch"),
					func(_ *terraform.State) error {
						if f.deploys != 1 {
							return fmt.Errorf("builds after create = %d", f.deploys)
						}
						return nil
					},
				),
			},
			{
				Config: f.siteConfig("Docs", githubSite("    credential_id = \"cred1\"\n    branch = \"next\"")),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "state", "running"),
					resource.TestCheckResourceAttr(addr, "deployment.branch", "next"),
					func(_ *terraform.State) error {
						last := f.deploymentReq[len(f.deploymentReq)-1]
						if f.deploys != 2 || last["branch"] != "next" || len(last) != 1 {
							return fmt.Errorf("builds = %d, patch = %v", f.deploys, last)
						}
						return nil
					},
				),
			},
			{
				Config: f.siteConfig("Docs", githubSite("    credential_id = \"cred1\"\n    branch = \"next\"\n    auto_deploy_enabled = true")),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "deployment.auto_deploy_enabled", "true"),
					resource.TestCheckResourceAttr(addr, "deployment.auto_deploy_branch", "next"),
					func(_ *terraform.State) error {
						if f.deploys != 2 {
							return fmt.Errorf("auto deploy toggle triggered a build: %d", f.deploys)
						}
						return nil
					},
				),
			},
			{
				Config: f.siteConfig("Docs", githubSite("    credential_id = \"cred1\"\n    branch = \"next\"\n    auto_deploy_enabled = false")),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "deployment.auto_deploy_enabled", "false"),
					resource.TestCheckNoResourceAttr(addr, "deployment.auto_deploy_branch"),
				),
			},
			{Config: f.siteConfig("Docs", githubSite("    credential_id = \"cred1\"\n    branch = \"next\"\n    auto_deploy_enabled = false")), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
}

func TestUnitStaticSite_githubFirstBuildFailure(t *testing.T) {
	f := newFakeStaticAPI()
	f.failFirst = true
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      f.siteConfig("Docs", githubSite("")),
			ExpectError: regexp.MustCompile(`entered\s+state\s+"failed"`),
		}},
	})
}

func TestUnitStaticSite_githubDeploymentRecordLags(t *testing.T) {
	f := newFakeStaticAPI()
	f.lagListings = 2
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: f.siteConfig("Docs", githubSite("")),
			Check:  resource.TestCheckResourceAttr("lyngbak_static_site.t", "state", "running"),
		}},
	})
}

func TestUnitStaticSite_githubRebuildFailure(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.siteConfig("Docs", githubSite(""))},
			{
				PreConfig:   func() { f.mu.Lock(); f.failRebuild = true; f.mu.Unlock() },
				Config:      f.siteConfig("Docs", githubSite("    branch = \"next\"")),
				ExpectError: regexp.MustCompile(`newest\s+deployment\s+of\s+static\s+site\s+site1\s+is\s+failed`),
			},
		},
	})
}

func TestUnitStaticSite_importAndExternalDelete(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	addr := "lyngbak_static_site.t"
	cfg := f.siteConfig("Docs", `    source_type = "sftp"`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.TestCheckResourceAttr(addr, "sftp_username", "docs")},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
			{
				PreConfig:          func() { f.mu.Lock(); f.site = nil; f.mu.Unlock() },
				Config:             cfg,
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestUnitStaticSite_importReadsBuildEnv(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	addr := "lyngbak_static_site.t"
	cfg := f.provider() + `
resource "lyngbak_static_site" "t" {
  name       = "docs"
  label      = "Docs"
  project_id = "proj1"
  build_env  = { MODE = "prod" }
  deployment = { source_type = "zip" }
}
`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
		},
	})
}

func TestUnitStaticSite_sourceAttributesValidated(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	cases := []struct {
		body string
		err  string
	}{
		{"    source_type = \"zip\"\n    repository = \"a/b\"", "deployment.repository\\s+is\\s+not\\s+used\\s+by\\s+the\\s+\"zip\""},
		{"    source_type = \"sftp\"\n    output_dir = \"dist\"", "deployment.output_dir\\s+is\\s+not\\s+used\\s+by\\s+the\\s+\"sftp\""},
		{"    source_type = \"git_push\"\n    branch = \"main\"", "deployment.branch\\s+is\\s+not\\s+used\\s+by\\s+the\\s+\"git_push\""},
		{"    source_type = \"github\"", "deployment.repository\\s+is\\s+required"},
		{"    source_type = \"github\"\n    repository = \"a/b\"\n    auto_deploy_branch = \"x\"", "auto_deploy_branch\\s+requires\\s+auto_deploy_enabled"},
		{"    source_type = \"ftp\"", "value must be one of"},
	}
	var steps []resource.TestStep
	for _, c := range cases {
		steps = append(steps, resource.TestStep{Config: f.siteConfig("Docs", c.body), PlanOnly: true, ExpectError: regexp.MustCompile(c.err)})
	}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProviderFactories, Steps: steps})
}

func TestUnitStaticSite_nameValidated(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	var steps []resource.TestStep
	for _, name := range []string{"1docs", "docs_x", "-docs", "Docs", "docs-", "do--cs", strings.Repeat("a", 41)} {
		cfg := strings.Replace(f.siteConfig("Docs", `    source_type = "zip"`), `"docs"`, fmt.Sprintf("%q", name), 1)
		steps = append(steps, resource.TestStep{Config: cfg, PlanOnly: true, ExpectError: regexp.MustCompile(`start\s+with\s+a\s+lowercase|at\s+most\s+40`)})
	}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProviderFactories, Steps: steps})
}

func (f *fakeStaticAPI) domainConfig(names ...string) string {
	out := f.siteConfig("Docs", `    source_type = "zip"`)
	for i, n := range names {
		out += fmt.Sprintf(`
resource "lyngbak_static_site_domain" "d%d" {
  static_site_id = lyngbak_static_site.t.id
  name           = %q
}
`, i, n)
	}
	return out
}

func TestUnitStaticSiteDomain_lifecycle(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	addr := "lyngbak_static_site_domain.d0"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.domainConfig("blog.example.com"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "site1/d1"),
					resource.TestCheckResourceAttr(addr, "name", "blog.example.com"),
					resource.TestCheckResourceAttr(addr, "verification_token", "tok"),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateId: "site1/d1"},
			{
				Config:           f.domainConfig("news.example.com"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "site1/d2"),
					resource.TestCheckResourceAttr(addr, "name", "news.example.com"),
				),
			},
		},
	})
}

func TestUnitStaticSiteDomain_apexAndWWWPair(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.domainConfig("example.com", "www.example.com"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("lyngbak_static_site_domain.d0", "name", "example.com"),
					resource.TestCheckResourceAttr("lyngbak_static_site_domain.d1", "name", "www.example.com"),
					func(st *terraform.State) error {
						a, b := st.RootModule().Resources["lyngbak_static_site_domain.d0"], st.RootModule().Resources["lyngbak_static_site_domain.d1"]
						if a.Primary.ID == b.Primary.ID {
							return fmt.Errorf("both domains resolved to %s", a.Primary.ID)
						}
						return nil
					},
					func(_ *terraform.State) error {
						if len(f.domains) != 2 {
							return fmt.Errorf("server holds %d domains, want 2", len(f.domains))
						}
						return nil
					},
				),
			},
			{Config: f.domainConfig("example.com", "www.example.com"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
}

func TestUnitStaticSiteDomain_conflictWithoutPairFails(t *testing.T) {
	f := newFakeStaticAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      f.domainConfig("blog.example.com", "blog.example.com"),
			ExpectError: regexp.MustCompile(`Name\s+has\s+already\s+been\s+taken`),
		}},
	})
}
