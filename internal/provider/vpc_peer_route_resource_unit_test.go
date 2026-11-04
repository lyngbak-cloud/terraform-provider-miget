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
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type fakeRouteAPI struct {
	mu          sync.Mutex
	applyCode   int
	applyBody   string
	routeStatus string
	holdPending bool
	applyCalls  int
	route       map[string]any
	siteStatus  string
	site        map[string]any
	server      *httptest.Server
}

func newFakeRouteAPI() *fakeRouteAPI {
	f := &fakeRouteAPI{routeStatus: "applied"}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeRouteAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const prefix = "/api/v1/vpcs/vpc1/"
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.URL.Path == prefix+"peer_routes" && r.Method == http.MethodPost:
		var in struct {
			Description string `json:"description"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		var description any
		if in.Description != "" {
			description = in.Description
		}
		f.route = map[string]any{"uuid": "r1", "cidr": "192.168.9.0/24", "gateway_kind": "wireguard", "description": description, "status": "pending"}
		write(f.route)
	case r.URL.Path == prefix+"peer_routes/apply":
		f.applyCalls++
		f.holdPending = false
		if f.applyCode != 0 {
			w.WriteHeader(f.applyCode)
			fmt.Fprint(w, f.applyBody)
			return
		}
		write([]any{f.route})
	case r.URL.Path == prefix+"peer_routes/r1" && f.route != nil:
		if r.Method == http.MethodDelete {
			f.route = nil
			write(map[string]any{})
			return
		}
		if f.route["status"] == "pending" && !f.holdPending {
			f.route["status"] = f.routeStatus
		}
		write(f.route)
	case r.URL.Path == prefix+"site_connections" && r.Method == http.MethodPost:
		f.site = map[string]any{"uuid": "c1", "name": "aws", "peer_kind": "aws", "peer_asn": nil, "remote_cidrs": []string{"198.51.100.0/24"}, "remote_gateways": []string{"203.0.113.10"}, "status": "pending", "public_ip": "192.0.2.1"}
		write(f.site)
	case r.URL.Path == prefix+"site_connections/c1" && f.site != nil:
		if r.Method == http.MethodDelete {
			f.site = nil
			write(map[string]any{})
			return
		}
		f.site["status"] = f.siteStatus
		write(f.site)
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
}

const benignApply = `{"errors":"There are no pending routes to apply"}`

func (f *fakeRouteAPI) config(body string) string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}
`, f.server.URL) + body
}

func (f *fakeRouteAPI) routeConfig() string {
	return f.config(`
resource "lyngbak_vpc_peer_route" "t" {
  vpc_id       = "vpc1"
  cidr         = "192.168.9.0/24"
  gateway_kind = "wireguard"
}
`)
}

func TestUnitVPCPeerRoute_benignApplyConflict(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	f.applyCode, f.applyBody = http.StatusUnprocessableEntity, benignApply
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: f.routeConfig(),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("lyngbak_vpc_peer_route.t", "status", "applied"),
				resource.TestCheckResourceAttr("lyngbak_vpc_peer_route.t", "description", ""),
			),
		}},
	})
}

func TestUnitVPCPeerRoute_restagedRouteIsReapplied(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	addr := "lyngbak_vpc_peer_route.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.routeConfig(),
				Check:  resource.TestCheckResourceAttr(addr, "status", "applied"),
			},
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					f.route["status"] = "pending"
					f.holdPending = true
					f.applyCalls = 0
				},
				Config: f.routeConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(addr, tfjsonpath.New("status"), knownvalue.StringExact("applied")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "applied"),
					func(*terraform.State) error {
						f.mu.Lock()
						defer f.mu.Unlock()
						if f.applyCalls != 1 {
							return fmt.Errorf("apply called %d times, want 1", f.applyCalls)
						}
						return nil
					},
				),
			},
			{
				Config:           f.routeConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
	})
}

func TestUnitVPCPeerRoute_restagedRouteToleratesNothingStaged(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	addr := "lyngbak_vpc_peer_route.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{Config: f.routeConfig()},
			{
				PreConfig: func() {
					f.mu.Lock()
					defer f.mu.Unlock()
					f.route["status"] = "pending"
					f.holdPending = true
					f.applyCode, f.applyBody = http.StatusUnprocessableEntity, benignApply
				},
				Config:           f.routeConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)}},
				Check:            resource.TestCheckResourceAttr(addr, "status", "applied"),
			},
		},
	})
}

func TestUnitVPCPeerRoute_removingDescriptionReplaces(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	addr := "lyngbak_vpc_peer_route.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.config(`
resource "lyngbak_vpc_peer_route" "t" {
  vpc_id       = "vpc1"
  cidr         = "192.168.9.0/24"
  gateway_kind = "wireguard"
  description  = "office"
}
`),
				Check: resource.TestCheckResourceAttr(addr, "description", "office"),
			},
			{
				Config: f.routeConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "description", ""),
			},
		},
	})
}

func TestUnitVPCPeerRoute_otherApplyErrorFailsAtOnce(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	f.applyCode, f.applyBody = http.StatusUnprocessableEntity, `{"errors":"publisher unavailable"}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      f.routeConfig(),
			ExpectError: regexp.MustCompile(`publisher\s+unavailable`),
		}},
	})
}

func TestUnitVPCPeerRoute_failedStatusFailsAtOnce(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	f.routeStatus = "failed"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config:      f.routeConfig(),
			ExpectError: regexp.MustCompile(`status\s+"failed"`),
		}},
	})
}

func TestUnitVPCPeerRoute_cidrValidated(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: f.config(`
resource "lyngbak_vpc_peer_route" "t" {
  vpc_id       = "vpc1"
  cidr         = "fd00::/8"
  gateway_kind = "wireguard"
}
`),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`Invalid\s+IPv4\s+range`),
		}},
	})
}

func TestUnitVPCSiteConnection_failedStatusFailsAtOnce(t *testing.T) {
	f := newFakeRouteAPI()
	defer f.server.Close()
	f.siteStatus = "failed"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: f.config(`
resource "lyngbak_vpc_site_connection" "t" {
  vpc_id       = "vpc1"
  name         = "aws"
  remote_cidrs = ["198.51.100.0/24"]
  tunnels = [{
    remote_gateway = "203.0.113.10"
    psk            = "k"
  }]
}
`),
			ExpectError: regexp.MustCompile(`status\s+"failed"`),
		}},
	})
}
