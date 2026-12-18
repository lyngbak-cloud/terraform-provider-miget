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

type fakeAPI struct {
	mu        sync.Mutex
	deletes   int
	deleted   bool
	postBody  string
	postDelay time.Duration
	getBody   string
	server    *httptest.Server
}

func newFakeAPI(postBody, getBody string) *fakeAPI {
	f := &fakeAPI{postBody: postBody, getBody: getBody}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/api/v1/plans":
		fmt.Fprint(w, `[{"code_name":"p","plan_type":"dev"},{"code_name":"p2","plan_type":"dev"}]`)
	case r.URL.Path == "/api/v1/resources" && r.Method == http.MethodPost:
		time.Sleep(f.postDelay)
		fmt.Fprint(w, f.postBody)
	case r.URL.Path == "/api/v1/resources/r1" && r.Method == http.MethodDelete:
		f.deletes++
		f.deleted = true
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/api/v1/resources/r1" && r.Method == http.MethodGet:
		if f.deleted {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
			return
		}
		fmt.Fprint(w, f.getBody)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
}

func (f *fakeAPI) config() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}

resource "lyngbak_resource" "t" {
  plan_code_name = "p"
  region_code    = "eu-east-1"
  timeouts {
    create = "30s"
  }
}
`, f.server.URL)
}

func TestUnitResource_failedCreateIsTainted(t *testing.T) {
	f := newFakeAPI(`{"uuid":"r1","state":"pending"}`, `{"uuid":"r1","state":"failed"}`)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.deletes != 1 {
				return fmt.Errorf("expected 1 DELETE, got %d", f.deletes)
			}
			return nil
		},
		Steps: []resource.TestStep{{
			Config:      f.config(),
			ExpectError: regexp.MustCompile("failed"),
		}},
	})
}

func TestUnitResource_createTimeoutBoundsRequest(t *testing.T) {
	f := newFakeAPI(`{"uuid":"r1","state":"active"}`, `{"uuid":"r1","state":"active"}`)
	f.postDelay = 3 * time.Second
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      strings.Replace(f.config(), `create = "30s"`, `create = "1s"`, 1),
			ExpectError: regexp.MustCompile(`context deadline exceeded`),
		}},
	})
}

func TestUnitResource_paymentPendingLeavesNoState(t *testing.T) {
	f := newFakeAPI(`{"message":"Resource creation is awaiting payment confirmation.","order_id":"o1"}`, `{}`)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.deletes != 0 {
				return fmt.Errorf("expected no DELETE, got %d", f.deletes)
			}
			return nil
		},
		Steps: []resource.TestStep{{
			Config:      f.config(),
			ExpectError: regexp.MustCompile("o1"),
		}},
	})
}

type componentFake struct {
	mu         sync.Mutex
	components []map[string]any
	puts       []map[string]any
	deleted    bool
	plan       string
	server     *httptest.Server
}

func newComponentFake() *componentFake {
	f := &componentFake{}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *componentFake) planName() string {
	if f.plan == "" {
		return "p"
	}
	return f.plan
}

func (f *componentFake) body() string {
	b, _ := json.Marshal(map[string]any{
		"uuid": "r1", "name": "n", "state": "active", "region_code": "eu",
		"plan":                 map[string]any{"code_name": f.planName()},
		"component_quantities": f.components,
	})
	return string(b)
}

func (f *componentFake) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/api/v1/plans":
		fmt.Fprint(w, `[{"code_name":"p","plan_type":"dev"},{"code_name":"p2","plan_type":"dev"}]`)
	case r.URL.Path == "/api/v1/resources" && r.Method == http.MethodPost:
		var in struct {
			Components []map[string]any `json:"components"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		if in.Components != nil {
			f.components = in.Components
		}
		fmt.Fprint(w, f.body())
	case r.URL.Path == "/api/v1/resources/r1" && r.Method == http.MethodPut:
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		f.puts = append(f.puts, in)
		f.plan, _ = in["plan_code_name"].(string)
		f.components = nil
		if cs, ok := in["components"].([]any); ok {
			for _, c := range cs {
				f.components = append(f.components, c.(map[string]any))
			}
		}
		fmt.Fprint(w, f.body())
	case r.URL.Path == "/api/v1/resources/r1" && r.Method == http.MethodGet:
		if f.deleted {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":"not found"}`)
			return
		}
		fmt.Fprint(w, f.body())
	case r.URL.Path == "/api/v1/resources/r1" && r.Method == http.MethodDelete:
		f.deleted = true
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
}

func (f *componentFake) config(components string) string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}

resource "lyngbak_resource" "t" {
  plan_code_name = "p"
  region_code    = "eu-east-1"
  %s
}
`, f.server.URL, components)
}

func TestUnitResource_componentRemovalSendsFullSet(t *testing.T) {
	f := newComponentFake()
	defer f.server.Close()
	two := `components = [{ code_name = "x", quantity = 1 }, { code_name = "y", quantity = 2 }]`
	one := `components = [{ code_name = "x", quantity = 1 }]`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.config(two), Check: resource.TestCheckResourceAttr("lyngbak_resource.t", "components.#", "2")},
			{
				Config: f.config(one),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("lyngbak_resource.t", "components.#", "1"),
					func(*terraform.State) error {
						f.mu.Lock()
						defer f.mu.Unlock()
						if len(f.puts) != 1 {
							return fmt.Errorf("expected 1 PUT, got %d", len(f.puts))
						}
						cs, _ := f.puts[0]["components"].([]any)
						if len(cs) != 1 || cs[0].(map[string]any)["code_name"] != "x" {
							return fmt.Errorf("unexpected components in PUT: %v", f.puts[0]["components"])
						}
						return nil
					},
				),
			},
		},
	})
}

func TestUnitResource_unmanagedComponentsPreservedOnPlanChange(t *testing.T) {
	f := newComponentFake()
	defer f.server.Close()
	cfg := func(plan string) string {
		return strings.Replace(f.config(""), `plan_code_name = "p"`, `plan_code_name = "`+plan+`"`, 1)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				PreConfig: func() { f.components = []map[string]any{{"code_name": "x", "quantity": float64(3)}} },
				Config:    cfg("p"),
			},
			{
				Config: cfg("p2"),
				Check: func(*terraform.State) error {
					f.mu.Lock()
					defer f.mu.Unlock()
					if len(f.puts) != 1 {
						return fmt.Errorf("expected 1 PUT, got %d", len(f.puts))
					}
					cs, _ := f.puts[0]["components"].([]any)
					if len(cs) != 1 {
						return fmt.Errorf("components not preserved: %v", f.puts[0])
					}
					return nil
				},
			},
		},
	})
}

func TestUnitResource_respellingRegionKeepsResource(t *testing.T) {
	f := newComponentFake()
	defer f.server.Close()
	addr := "lyngbak_resource.t"
	long := f.config("")
	short := strings.Replace(long, `region_code    = "eu-east-1"`, `region_code    = "eu"`, 1)
	inPlace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}}
	notDeleted := func(*terraform.State) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.deleted {
			return fmt.Errorf("the resource was deleted")
		}
		return nil
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: long, Check: resource.TestCheckResourceAttr(addr, "region_code", "eu-east-1")},
			{Config: short, ConfigPlanChecks: inPlace, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(addr, "region_code", "eu"), notDeleted)},
			{Config: long, ConfigPlanChecks: inPlace, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttr(addr, "region_code", "eu-east-1"), notDeleted)},
		},
	})
}
