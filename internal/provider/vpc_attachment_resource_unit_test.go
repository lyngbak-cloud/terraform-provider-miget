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

type fakeVPCAttachmentAPI struct {
	mu         sync.Mutex
	failCreate bool
	failDetach bool
	status     string
	kind       string
	target     string
	present    bool
	static     bool
	sentStatic *bool
	server     *httptest.Server
}

func newFakeVPCAttachmentAPI(failCreate, failDetach bool) *fakeVPCAttachmentAPI {
	f := &fakeVPCAttachmentAPI{failCreate: failCreate, failDetach: failDetach}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeVPCAttachmentAPI) body() string {
	v4, v6 := "null", "null"
	if f.static {
		v4, v6 = `"192.0.2.254"`, `"2001:db8::fffe"`
	}
	return fmt.Sprintf(`{"uuid":"att1","status":%q,"attachable_type":%q,"attachable_uuid":%q,"workload_name":"w","subnet_uuid":"sub1","subnet_name":"default","fqdn":"w.internal","static_ip":%t,"address_v4":%s,"address_v6":%s}`, f.status, f.kind, f.target, f.static, v4, v6)
}

func (f *fakeVPCAttachmentAPI) sentStaticIP() *bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sentStatic
}

func (f *fakeVPCAttachmentAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	const prefix = "/api/v1/vpcs/vpc1/attachments"
	switch {
	case r.URL.Path == prefix && r.Method == http.MethodPost:
		var in struct {
			Type     string `json:"attachable_type"`
			UUID     string `json:"attachable_uuid"`
			StaticIP *bool  `json:"static_ip"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.kind, f.target = in.Type, in.UUID
		f.sentStatic = in.StaticIP
		f.static = in.StaticIP != nil && *in.StaticIP
		f.present = true
		f.status = "pending"
		fmt.Fprint(w, f.body())
	case r.URL.Path == prefix+"/att1" && f.present:
		switch r.Method {
		case http.MethodDelete:
			if f.failDetach {
				f.failDetach = false
				f.status = "failed"
			} else {
				f.present = false
				f.status = "detaching"
			}
			fmt.Fprint(w, f.body())
		default:
			if f.status == "pending" {
				f.status = "active"
				if f.failCreate {
					f.status = "failed"
					f.failCreate = false
					f.present = true
				}
			}
			fmt.Fprint(w, f.body())
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"not found"}`)
	}
}

func (f *fakeVPCAttachmentAPI) config(attachableType, attachableID string) string {
	return f.configWith(attachableType, attachableID, "")
}

func (f *fakeVPCAttachmentAPI) configWith(attachableType, attachableID, extra string) string {
	return fmt.Sprintf(`
provider "lyngbak" {
  api_url      = "%s/api/v1"
  api_token    = "x"
  workspace_id = "w"
}

resource "lyngbak_vpc_attachment" "t" {
  vpc_id          = "vpc1"
  subnet_id       = "sub1"
  attachable_type = %q
  attachable_id   = %q
%s}
`, f.server.URL, attachableType, attachableID, extra)
}

func TestUnitVPCAttachment_addonIDWithSlashRejected(t *testing.T) {
	f := newFakeVPCAttachmentAPI(false, false)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      f.config("Addon", "app1/addon1"),
				ExpectError: regexp.MustCompile(`(?s)bare\s+add-on\s+UUID.*lyngbak_app_addon\.<name>\.uuid`),
			},
		},
	})
}

func TestUnitVPCAttachment_addonBareUUIDAccepted(t *testing.T) {
	f := newFakeVPCAttachmentAPI(false, false)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.config("Addon", "addon1"),
				Check:  resource.TestCheckResourceAttr("lyngbak_vpc_attachment.t", "status", "active"),
			},
		},
	})
}

func TestUnitVPCAttachment_failedCreateMessage(t *testing.T) {
	f := newFakeVPCAttachmentAPI(true, false)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      f.config("App", "app1"),
				ExpectError: regexp.MustCompile(`(?s)daemon\s+reported\s+a\s+failure.*no\s+reason.*deployed\s+and\s+running\s+in\s+the\s+VPC`),
			},
		},
	})
}

func TestUnitVPCAttachment_failedDetachMessage(t *testing.T) {
	f := newFakeVPCAttachmentAPI(false, true)
	defer f.server.Close()
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.config("App", "app1"),
				Check:  resource.TestCheckResourceAttr("lyngbak_vpc_attachment.t", "status", "active"),
			},
			{
				Config:      f.config("App", "app1"),
				Destroy:     true,
				ExpectError: regexp.MustCompile(`(?s)daemon\s+reported\s+a\s+failure.*no\s+reason.*state\s+rm`),
			},
		},
	})
}

const staticIPAttribute = "  static_ip       = true\n"

func TestUnitVPCAttachment_staticIP(t *testing.T) {
	f := newFakeVPCAttachmentAPI(false, false)
	defer f.server.Close()
	addr := "lyngbak_vpc_attachment.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.configWith("App", "app1", staticIPAttribute),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "static_ip", "true"),
					resource.TestCheckResourceAttr(addr, "address_v4", "192.0.2.254"),
					resource.TestCheckResourceAttr(addr, "address_v6", "2001:db8::fffe"),
					func(*terraform.State) error {
						if got := f.sentStaticIP(); got == nil || !*got {
							return fmt.Errorf("static_ip was not sent as true")
						}
						return nil
					},
				),
			},
			{
				Config: f.configWith("App", "app1", staticIPAttribute+"  timeouts {\n    create = \"30m\"\n  }\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(addr, tfjsonpath.New("address_v4"), knownvalue.StringExact("192.0.2.254")),
						plancheck.ExpectKnownValue(addr, tfjsonpath.New("address_v6"), knownvalue.StringExact("2001:db8::fffe")),
					},
				},
				Check: resource.TestCheckResourceAttr(addr, "address_v4", "192.0.2.254"),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
		},
	})
}

func TestUnitVPCAttachment_dynamicByDefault(t *testing.T) {
	f := newFakeVPCAttachmentAPI(false, false)
	defer f.server.Close()
	addr := "lyngbak_vpc_attachment.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.config("App", "app1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "static_ip", "false"),
					resource.TestCheckNoResourceAttr(addr, "address_v4"),
					resource.TestCheckNoResourceAttr(addr, "address_v6"),
					func(*terraform.State) error {
						if got := f.sentStaticIP(); got != nil {
							return fmt.Errorf("static_ip sent as %v, want it omitted", *got)
						}
						return nil
					},
				),
			},
			{
				Config:           f.config("App", "app1"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
		},
	})
}

func TestUnitVPCAttachment_staticIPChangeReplaces(t *testing.T) {
	f := newFakeVPCAttachmentAPI(false, false)
	defer f.server.Close()
	addr := "lyngbak_vpc_attachment.t"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: f.config("App", "app1"),
				Check:  resource.TestCheckResourceAttr(addr, "static_ip", "false"),
			},
			{
				Config: f.configWith("App", "app1", staticIPAttribute),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectUnknownValue(addr, tfjsonpath.New("address_v4")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "static_ip", "true"),
					resource.TestCheckResourceAttr(addr, "address_v4", "192.0.2.254"),
				),
			},
			{
				Config: f.config("App", "app1"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectUnknownValue(addr, tfjsonpath.New("address_v4")),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "static_ip", "false"),
					resource.TestCheckNoResourceAttr(addr, "address_v4"),
					resource.TestCheckNoResourceAttr(addr, "address_v6"),
				),
			},
		},
	})
}
