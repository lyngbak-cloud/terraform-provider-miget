package provider_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type fakeWebhookAPI struct {
	mu         sync.Mutex
	webhook    map[string]any
	createReq  map[string]any
	updateReqs []map[string]any
	deletes    int
	vanish     bool
	server     *httptest.Server
}

func newFakeWebhookAPI() *fakeWebhookAPI {
	f := &fakeWebhookAPI{}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeWebhookAPI) write(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func normalizeList(v any) []any {
	in, _ := v.([]any)
	out := make([]string, 0, len(in))
	for _, e := range in {
		out = append(out, e.(string))
	}
	sort.Strings(out)
	res := make([]any, len(out))
	for i, s := range out {
		res[i] = s
	}
	return res
}

func (f *fakeWebhookAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const prefix = "/api/v1/webhooks"
	switch {
	case r.URL.Path == prefix && r.Method == http.MethodPost:
		in := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.createReq = in
		if in["name"] == "taken" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"error":"Validation failed","details":{"name":["has already been taken"]}}`)
			return
		}
		apps := []any{}
		if v, ok := in["app_uuids"]; ok {
			apps = normalizeList(v)
		}
		enabled, review := true, false
		if v, ok := in["enabled"].(bool); ok {
			enabled = v
		}
		if v, ok := in["include_review_apps"].(bool); ok {
			review = v
		}
		f.vanish = false
		f.webhook = map[string]any{
			"uuid": "wh1", "name": in["name"], "url": in["url"], "enabled": enabled,
			"event_filter": normalizeList(in["event_filter"]), "app_uuids": apps, "include_review_apps": review,
			"created_at": "2026-11-03T10:00:00Z", "updated_at": "2026-11-03T10:00:00Z",
		}
		out := map[string]any{"secret": "whsec_topsecret"}
		for k, v := range f.webhook {
			out[k] = v
		}
		w.WriteHeader(http.StatusCreated)
		f.write(w, out)
	case r.URL.Path == prefix+"/wh1" && f.webhook != nil && !f.vanish:
		switch r.Method {
		case http.MethodGet:
			f.write(w, f.webhook)
		case http.MethodPut:
			in := map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.updateReqs = append(f.updateReqs, in)
			for k, v := range in {
				if k == "event_filter" || k == "app_uuids" {
					v = normalizeList(v)
				}
				f.webhook[k] = v
			}
			f.write(w, f.webhook)
		case http.MethodDelete:
			f.deletes++
			f.webhook = nil
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"Webhook not found"}`)
	}
}

func (f *fakeWebhookAPI) provider() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}
`, f.server.URL)
}

func (f *fakeWebhookAPI) config(extra string) string {
	return f.provider() + fmt.Sprintf(`
resource "lyngbak_webhook" "t" {
  name         = "deploys"
  url          = "https://hooks.example.test/in"
  event_filter = ["deploy_ended", "deploy_started"]
%s
}
`, extra)
}

func TestUnitWebhook_lifecycle(t *testing.T) {
	f := newFakeWebhookAPI()
	defer f.server.Close()
	addr := "lyngbak_webhook.t"
	cfg := f.config("")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "secret")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "wh1"),
					resource.TestCheckResourceAttr(addr, "name", "deploys"),
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestCheckResourceAttr(addr, "include_review_apps", "false"),
					resource.TestCheckResourceAttr(addr, "event_filter.#", "2"),
					resource.TestCheckResourceAttr(addr, "app_ids.#", "0"),
					resource.TestCheckResourceAttr(addr, "secret", "whsec_topsecret"),
					func(_ *terraform.State) error {
						if f.createReq["enabled"] != true || f.createReq["include_review_apps"] != false {
							return fmt.Errorf("create request = %v", f.createReq)
						}
						if _, ok := f.createReq["app_uuids"]; ok {
							return fmt.Errorf("empty app_uuids sent: %v", f.createReq)
						}
						return nil
					},
				),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: f.config("  app_ids = [\"app1\", \"app2\"]\n  enabled = false\n  include_review_apps = true\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "enabled", "false"),
					resource.TestCheckResourceAttr(addr, "include_review_apps", "true"),
					resource.TestCheckResourceAttr(addr, "app_ids.#", "2"),
					resource.TestCheckResourceAttr(addr, "secret", "whsec_topsecret"),
					func(_ *terraform.State) error {
						if len(f.updateReqs) != 1 || f.deletes != 0 {
							return fmt.Errorf("updates = %v deletes = %d", f.updateReqs, f.deletes)
						}
						return nil
					},
				),
			},
			{
				Config: strings.Replace(f.config(""), `["deploy_ended", "deploy_started"]`, `["quota_alert"]`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "event_filter.#", "1"),
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestCheckResourceAttr(addr, "app_ids.#", "0"),
					func(_ *terraform.State) error {
						last := f.updateReqs[len(f.updateReqs)-1]
						if apps, ok := last["app_uuids"].([]any); !ok || len(apps) != 0 {
							return fmt.Errorf("app_uuids not cleared: %v", last)
						}
						return nil
					},
				),
			},
		},
	})
	if f.deletes != 1 {
		t.Fatalf("deletes = %d", f.deletes)
	}
}

func TestUnitWebhook_import(t *testing.T) {
	f := newFakeWebhookAPI()
	defer f.server.Close()
	addr := "lyngbak_webhook.t"
	cfg := f.config("")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secret"}},
			{
				ResourceName:  addr,
				ImportState:   true,
				ImportStateId: "wh1",
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if _, ok := states[0].Attributes["secret"]; ok {
						return fmt.Errorf("secret imported: %v", states[0].Attributes["secret"])
					}
					return nil
				},
			},
		},
	})
}

func TestUnitWebhook_secretAfterImportedUpdate(t *testing.T) {
	f := newFakeWebhookAPI()
	defer f.server.Close()
	f.webhook = map[string]any{
		"uuid": "wh1", "name": "deploys", "url": "https://hooks.example.test/in", "enabled": true,
		"event_filter": []any{"deploy_ended", "deploy_started"}, "app_uuids": []any{}, "include_review_apps": false,
	}
	addr := "lyngbak_webhook.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:             f.config("  enabled = false\n"),
				ResourceName:       addr,
				ImportState:        true,
				ImportStateId:      "wh1",
				ImportStatePersist: true,
			},
			{
				Config: f.config("  enabled = false\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "enabled", "false"),
					resource.TestCheckNoResourceAttr(addr, "secret"),
				),
			},
		},
	})
}

func TestUnitWebhook_disappears(t *testing.T) {
	f := newFakeWebhookAPI()
	defer f.server.Close()
	cfg := f.config("")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() { f.mu.Lock(); f.vanish = true; f.mu.Unlock() },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("lyngbak_webhook.t", plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestUnitWebhook_serverRefusal(t *testing.T) {
	f := newFakeWebhookAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      strings.Replace(f.config(""), `"deploys"`, `"taken"`, 1),
				ExpectError: regexp.MustCompile(`(?s)name\s+has\s+already\s+been\s+taken`),
			},
		},
	})
}

func TestUnitWebhook_validation(t *testing.T) {
	f := newFakeWebhookAPI()
	defer f.server.Close()
	cases := map[string]struct {
		config string
		err    string
	}{
		"unknown event":  {strings.Replace(f.config(""), `"deploy_started"`, `"deploy_finished"`, 1), `deploy_finished`},
		"empty events":   {strings.Replace(f.config(""), `["deploy_ended", "deploy_started"]`, `[]`, 1), `at least 1`},
		"padded name":    {strings.Replace(f.config(""), `"deploys"`, `" deploys"`, 1), `whitespace`},
		"missing events": {f.provider() + "resource \"lyngbak_webhook\" \"t\" {\n  name = \"a\"\n  url = \"https://x.example.test\"\n}\n", `event_filter`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories,
				Steps:                    []resource.TestStep{{Config: tc.config, PlanOnly: true, ExpectError: regexp.MustCompile(tc.err)}},
			})
		})
	}
}
