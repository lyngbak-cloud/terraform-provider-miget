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

type fakeRestrictionAPI struct {
	mu           sync.Mutex
	restrictions []map[string]any
	nextID       int
	createReqs   []map[string]any
	deleted      []string
	projectGone  bool
	server       *httptest.Server
}

func newFakeRestrictionAPI() *fakeRestrictionAPI {
	f := &fakeRestrictionAPI{nextID: 10}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeRestrictionAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, body string) {
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}
	const prefix = "/api/v1/projects/proj1"
	switch {
	case r.URL.Path == prefix && r.Method == http.MethodGet:
		if f.projectGone {
			fail(http.StatusNotFound, `{"error":"Project not found"}`)
			return
		}
		list := f.restrictions
		if list == nil {
			list = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"uuid": "proj1", "name": "p", "resources": []any{}, "restrictions": list})
	case r.URL.Path == prefix+"/restrictions" && r.Method == http.MethodPost:
		in := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.createReqs = append(f.createReqs, in)
		if in["user_email"] == "plain@example.test" {
			fail(http.StatusUnprocessableEntity, `{"errors":"Restricting projects is available on organization and enterprise plans"}`)
			return
		}
		f.nextID++
		entry := map[string]any{"id": f.nextID, "subject_type": "role", "user_uuid": nil, "role_name": in["role_name"]}
		if email, ok := in["user_email"]; ok {
			entry = map[string]any{"id": f.nextID, "subject_type": "user", "user_uuid": "u-" + email.(string), "role_name": nil}
		}
		f.restrictions = append(f.restrictions, entry)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(entry)
	case strings.HasPrefix(r.URL.Path, prefix+"/restrictions/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(r.URL.Path, prefix+"/restrictions/")
		for i, e := range f.restrictions {
			if fmt.Sprint(e["id"]) == id {
				f.restrictions = append(f.restrictions[:i], f.restrictions[i+1:]...)
				f.deleted = append(f.deleted, id)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		fail(http.StatusNotFound, `{"error":"Project or access entry not found"}`)
	default:
		fail(http.StatusNotFound, `{"error":"not found"}`)
	}
}

func (f *fakeRestrictionAPI) config(body string) string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}

resource "lyngbak_project_restriction" "t" {
  project_id = "proj1"
%s
}
`, f.server.URL, body)
}

func TestUnitProjectRestriction_role(t *testing.T) {
	f := newFakeRestrictionAPI()
	defer f.server.Close()
	addr := "lyngbak_project_restriction.t"
	cfg := f.config("  role_name = \"developers\"\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "proj1/11"),
					resource.TestCheckResourceAttr(addr, "role_name", "developers"),
					resource.TestCheckNoResourceAttr(addr, "user_email"),
					func(_ *terraform.State) error {
						if len(f.createReqs) != 1 || len(f.createReqs[0]) != 1 {
							return fmt.Errorf("create requests = %v", f.createReqs)
						}
						return nil
					},
				),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{
				Config: f.config("  role_name = \"operators\"\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "id", "proj1/12"),
			},
		},
	})
	if len(f.restrictions) != 0 || len(f.deleted) != 2 {
		t.Fatalf("restrictions = %v deleted = %v", f.restrictions, f.deleted)
	}
}

func TestUnitProjectRestriction_user(t *testing.T) {
	f := newFakeRestrictionAPI()
	defer f.server.Close()
	addr := "lyngbak_project_restriction.t"
	cfg := f.config("  user_email = \"dev@example.test\"\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "user_email", "dev@example.test"),
					resource.TestCheckNoResourceAttr(addr, "role_name"),
				),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"user_email"}},
			{
				Config: f.config("  user_email = \"other@example.test\"\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
			},
		},
	})
}

func TestUnitProjectRestriction_importedUserEntryAdoptsEmail(t *testing.T) {
	f := newFakeRestrictionAPI()
	defer f.server.Close()
	f.restrictions = []map[string]any{{"id": 5, "subject_type": "user", "user_uuid": "u1", "role_name": nil}}
	addr := "lyngbak_project_restriction.t"
	cfg := f.config("  user_email = \"dev@example.test\"\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg, ResourceName: addr, ImportState: true, ImportStateId: "proj1/5", ImportStatePersist: true},
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "user_email", "dev@example.test"),
			},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
	if len(f.createReqs) != 0 {
		t.Fatalf("adopting an imported entry created: %v", f.createReqs)
	}
}

func TestUnitProjectRestriction_disappears(t *testing.T) {
	f := newFakeRestrictionAPI()
	defer f.server.Close()
	addr := "lyngbak_project_restriction.t"
	cfg := f.config("  role_name = \"developers\"\n")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg},
			{
				PreConfig: func() { f.mu.Lock(); f.restrictions = nil; f.mu.Unlock() },
				Config:    cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
			},
			{
				PreConfig: func() { f.mu.Lock(); f.projectGone = true; f.mu.Unlock() },
				Config:    cfg,
				PlanOnly:  true, ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestUnitProjectRestriction_planRefusal(t *testing.T) {
	f := newFakeRestrictionAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.config("  user_email = \"plain@example.test\"\n"), ExpectError: regexp.MustCompile(`(?s)organization\s+and\s+enterprise`)},
		},
	})
}

func TestUnitProjectRestriction_validation(t *testing.T) {
	f := newFakeRestrictionAPI()
	defer f.server.Close()
	cases := map[string]string{
		"neither": "",
		"both":    "  user_email = \"a@example.test\"\n  role_name = \"r\"\n",
		"empty":   "  role_name = \"\"\n",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories,
				Steps:                    []resource.TestStep{{Config: f.config(body), PlanOnly: true, ExpectError: regexp.MustCompile(`(?s)(user_email|role_name)`)}},
			})
		})
	}
}
