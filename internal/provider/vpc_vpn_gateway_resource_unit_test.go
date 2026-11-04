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

type fakeVPNAPI struct {
	mu              sync.Mutex
	failGateway     bool
	configGone      bool
	gateway         map[string]any
	gatewayRequest  map[string]any
	user            map[string]any
	configReads     int
	configAvailable bool
	failUser        bool
	userDeleting    bool
	failedPolls     int
	configRaces     int
	server          *httptest.Server
}

func newFakeVPNAPI() *fakeVPNAPI {
	f := &fakeVPNAPI{}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeVPNAPI) write(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeVPNAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const prefix = "/api/v1/vpcs/vpc1/"
	notFound := func() {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
	switch {
	case r.URL.Path == prefix+"vpn_gateways" && r.Method == http.MethodPost:
		f.gatewayRequest = map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&f.gatewayRequest)
		kind := f.gatewayRequest["kind"].(string)
		f.gateway = map[string]any{"uuid": "gw1", "kind": kind, "status": "pending", "endpoint": nil, "external_port": nil, "public_ip": nil, "organization": nil, "client_id": nil}
		if kind == "wireguard" {
			f.gateway["endpoint"] = "wg.example.test"
			f.gateway["external_port"] = 51820
		}
		if kind == "cloudflare" {
			f.gateway["organization"] = f.gatewayRequest["organization"]
			f.gateway["client_id"] = f.gatewayRequest["client_id"]
		}
		f.write(w, f.gateway)
	case r.URL.Path == prefix+"vpn_gateways/gw1" && f.gateway != nil:
		switch r.Method {
		case http.MethodDelete:
			f.gateway["status"] = "disabling"
			f.write(w, f.gateway)
		default:
			switch f.gateway["status"] {
			case "pending":
				f.gateway["status"] = "active"
				if f.failGateway {
					f.gateway["status"] = "failed"
				}
			case "disabling":
				f.gateway = nil
				f.user = nil
				notFound()
				return
			}
			f.write(w, f.gateway)
		}
	case r.URL.Path == prefix+"vpn_users" && r.Method == http.MethodPost:
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.configAvailable = true
		f.user = map[string]any{"uuid": "u1", "name": in["name"], "status": "pending", "public_key": "cHVibGlj", "allocated_v4": nil, "config_available": true}
		f.write(w, f.user)
	case r.URL.Path == prefix+"vpn_users/u1/config" && f.user != nil:
		f.configReads++
		if f.configRaces > 0 {
			f.configRaces--
			w.WriteHeader(http.StatusGone)
			fmt.Fprint(w, `{"error":"This device is still being registered"}`)
			return
		}
		if !f.configAvailable || f.user["status"] != "active" {
			w.WriteHeader(http.StatusGone)
			fmt.Fprint(w, `{"error":"The key for this device is no longer available"}`)
			return
		}
		f.configAvailable = false
		f.write(w, map[string]any{"filename": fmt.Sprintf("%s.conf", f.user["name"]), "config": "[Interface]\nPrivateKey = cHJpdmF0ZQ==\nAddress = 10.250.0.2/32\n\n[Peer]\nEndpoint = wg.example.test:51820\n"})
	case r.URL.Path == prefix+"vpn_users/u1" && f.user != nil:
		switch r.Method {
		case http.MethodDelete:
			f.userDeleting = true
			f.write(w, f.user)
		default:
			if f.userDeleting {
				if f.failedPolls == 0 {
					f.user = nil
					notFound()
					return
				}
				f.failedPolls--
			}
			if f.user["status"] == "pending" && f.failUser {
				f.user["status"] = "failed"
			}
			if f.user["status"] == "pending" {
				f.user["status"] = "active"
				f.user["allocated_v4"] = "10.250.0.2/32"
				if f.configGone {
					f.configAvailable = false
				}
			}
			f.user["config_available"] = f.configAvailable
			f.write(w, f.user)
		}
	default:
		notFound()
	}
}

func (f *fakeVPNAPI) provider() string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}
`, f.server.URL)
}

func (f *fakeVPNAPI) gatewayConfig(body string) string {
	return f.provider() + `
resource "lyngbak_vpc_vpn_gateway" "t" {
  vpc_id = "vpc1"
` + body + `
}
`
}

func (f *fakeVPNAPI) userConfig() string {
	return f.gatewayConfig(`  kind = "wireguard"`) + `
resource "lyngbak_vpc_vpn_user" "t" {
  vpc_id = lyngbak_vpc_vpn_gateway.t.vpc_id
  name   = "laptop"
}
`
}

func TestUnitVPNGateway_kindFieldsValidated(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	cases := []struct {
		body string
		err  string
	}{
		{"  kind = \"cloudflare\"\n  organization = \"acme\"\n  client_id = \"id\"", "`client_secret`\\s+is\\s+required"},
		{"  kind = \"cloudflare\"\n  client_id = \"id\"\n  client_secret = \"s\"", "`organization`\\s+is\\s+required"},
		{"  kind = \"tailscale\"", "`auth_key`\\s+is\\s+required"},
		{"  kind = \"tailscale\"\n  auth_key = \"k\"\n  organization = \"acme\"", "`organization`\\s+is\\s+not\\s+used"},
		{"  kind = \"wireguard\"\n  auth_key = \"k\"", "`auth_key`\\s+is\\s+not\\s+used"},
		{"  kind = \"wireguard\"\n  client_secret = \"s\"", "`client_secret`\\s+is\\s+not\\s+used"},
		{"  kind = \"ipsec\"", "value must be one of"},
	}
	var steps []resource.TestStep
	for _, c := range cases {
		steps = append(steps, resource.TestStep{
			Config:      f.gatewayConfig(c.body),
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(c.err),
		})
	}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: acctest.ProviderFactories, Steps: steps})
}

func TestUnitVPNGateway_cloudflare(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	addr := "lyngbak_vpc_vpn_gateway.t"
	cfg := f.gatewayConfig("  kind = \"cloudflare\"\n  organization = \"acme\"\n  client_id = \"id.access\"\n  client_secret = \"shh\"")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "client_secret")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "vpc1/gw1"),
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "organization", "acme"),
					resource.TestCheckResourceAttr(addr, "client_id", "id.access"),
					resource.TestCheckResourceAttr(addr, "client_secret", "shh"),
					resource.TestCheckNoResourceAttr(addr, "endpoint"),
					resource.TestCheckNoResourceAttr(addr, "external_port"),
					func(_ *terraform.State) error {
						if f.gatewayRequest["client_secret"] != "shh" || f.gatewayRequest["organization"] != "acme" {
							return fmt.Errorf("create request did not carry the cloudflare settings")
						}
						return nil
					},
				),
			},
			{
				Config:           cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
	})
}

func TestUnitVPNGateway_wireguardSendsNoSecrets(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	addr := "lyngbak_vpc_vpn_gateway.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.gatewayConfig(`  kind = "wireguard"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "endpoint", "wg.example.test"),
					resource.TestCheckResourceAttr(addr, "external_port", "51820"),
					resource.TestCheckNoResourceAttr(addr, "public_ip"),
					resource.TestCheckNoResourceAttr(addr, "organization"),
					func(_ *terraform.State) error {
						if len(f.gatewayRequest) != 1 {
							return fmt.Errorf("wireguard create request = %v, want only the kind", f.gatewayRequest)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestUnitVPNGateway_failedCreateFailsFast(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	f.failGateway = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      f.gatewayConfig("  kind = \"cloudflare\"\n  organization = \"acme\"\n  client_id = \"id\"\n  client_secret = \"s\""),
				ExpectError: regexp.MustCompile(`(?s)entered\s+status\s+"failed".*no\s+reason.*team\s+name.*enroll\s+devices`),
			},
		},
	})
}

func TestUnitVPNUser_configReadOnceAndKept(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	addr := "lyngbak_vpc_vpn_user.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.userConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "config")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "vpc1/u1"),
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "allocated_v4", "10.250.0.2/32"),
					resource.TestCheckResourceAttr(addr, "public_key", "cHVibGlj"),
					resource.TestCheckResourceAttr(addr, "config_filename", "laptop.conf"),
					resource.TestCheckResourceAttrWith(addr, "config", func(v string) error {
						if !strings.Contains(v, "[Interface]") || !strings.Contains(v, "Endpoint = wg.example.test:51820") {
							return fmt.Errorf("config does not look like a WireGuard client config")
						}
						return nil
					}),
				),
			},
			{
				Config:           f.userConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check: func(_ *terraform.State) error {
					if f.configReads != 1 {
						return fmt.Errorf("config read %d times, want 1", f.configReads)
					}
					return nil
				},
			},
		},
	})
}

func TestUnitVPNUser_configUnavailable(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	f.configGone = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      f.userConfig(),
				ExpectError: regexp.MustCompile(`(?s)no\s+longer\s+available.*create\s+it\s+again`),
			},
		},
	})
	if f.configReads != 0 {
		t.Fatalf("config read %d times, want 0", f.configReads)
	}
}

func TestUnitVPNUser_failedUserIsDeleted(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	f.failUser = true
	f.failedPolls = 2
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      f.userConfig(),
				ExpectError: regexp.MustCompile(`entered\s+status\s+"failed"`),
			},
		},
	})
	if f.user != nil {
		t.Fatal("the failed user was not deleted")
	}
}

func TestUnitVPNUser_configRetriedWhileRegistering(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	f.configRaces = 2
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.userConfig(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("lyngbak_vpc_vpn_user.t", "config_filename", "laptop.conf"),
					func(_ *terraform.State) error {
						if f.configReads != 3 {
							return fmt.Errorf("config read %d times, want 3", f.configReads)
						}
						return nil
					},
				),
			},
		},
	})
}

func TestUnitVPNUser_configTimeout(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	f.configRaces = 1 << 20
	cfg := strings.Replace(f.userConfig(), `name   = "laptop"`, "name   = \"laptop\"\n  timeouts {\n    create = \"4s\"\n  }", 1)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      cfg,
				ExpectError: regexp.MustCompile(`Timed\s+out\s+waiting\s+for\s+the\s+VPN\s+user\s+config`),
			},
		},
	})
}

func TestUnitVPNUser_failedUserDeleteTimeout(t *testing.T) {
	f := newFakeVPNAPI()
	defer f.server.Close()
	f.failUser = true
	f.failedPolls = 1 << 20
	cfg := strings.Replace(f.userConfig(), `name   = "laptop"`, "name   = \"laptop\"\n  timeouts {\n    delete = \"3s\"\n  }", 1)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      cfg,
				ExpectError: regexp.MustCompile(`entered\s+status\s+"failed"`),
			},
			{
				Config:      cfg,
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)already\s+in\s+status\s+"failed"\s+before\s+deletion.*revoke\s+was\s+requested.*has\s+not\s+removed\s+it.*state\s+rm`),
			},
			{
				PreConfig: func() {
					f.mu.Lock()
					f.failedPolls = 0
					f.mu.Unlock()
				},
				Config:  cfg,
				Destroy: true,
			},
		},
	})
}
