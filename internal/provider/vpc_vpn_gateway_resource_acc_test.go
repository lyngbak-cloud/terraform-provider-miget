package provider_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func checkVPNDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	ctx := context.Background()
	for _, rs := range s.RootModule().Resources {
		vpc := rs.Primary.Attributes["vpc_id"]
		child := strings.TrimPrefix(rs.Primary.ID, vpc+"/")
		switch strings.TrimPrefix(strings.TrimPrefix(rs.Type, "lyngbak"), "miget") {
		case "_vpc_vpn_gateway":
			if _, err := c.VPN.GetGateway(ctx, vpc, child); !lyngbak.IsNotFound(err) {
				return fmt.Errorf("VPN gateway %s still exists: %v", rs.Primary.ID, err)
			}
		case "_vpc_vpn_user":
			if _, err := c.VPN.GetUser(ctx, vpc, child); !lyngbak.IsNotFound(err) {
				return fmt.Errorf("VPN user %s still exists: %v", rs.Primary.ID, err)
			}
		case "_vpc_peer_route":
			if _, err := c.VPN.GetPeerRoute(ctx, vpc, child); !lyngbak.IsNotFound(err) {
				return fmt.Errorf("VPC peer route %s still exists: %v", rs.Primary.ID, err)
			}
		case "_vpc_site_connection":
			if _, err := c.VPN.GetSiteConnection(ctx, vpc, child); !lyngbak.IsNotFound(err) {
				return fmt.Errorf("VPC site connection %s still exists: %v", rs.Primary.ID, err)
			}
		}
	}
	return checkVPCDestroyed(s)
}

func vpnVPCConfig(name, cidr string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_vpc" "t" {
  name        = %q
  region_code = "eu-east-1"
  cidr_v4     = %q
}
`, name, cidr)
}

func vpnWireguardConfig(name, cidr string) string {
	return vpnVPCConfig(name, cidr) + `
resource "lyngbak_vpc_vpn_gateway" "t" {
  vpc_id = lyngbak_vpc.t.id
  kind   = "wireguard"
}
`
}

func TestAccVPNGateway_wireguard(t *testing.T) {
	addr := "lyngbak_vpc_vpn_gateway.t"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPNDestroyed,
		Steps: []resource.TestStep{
			{
				Config: vpnWireguardConfig(acctest.RandomName(), "10.240.0.0/16"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "kind", "wireguard"),
					resource.TestCheckResourceAttrPair(addr, "vpc_id", "lyngbak_vpc.t", "id"),
					resource.TestCheckResourceAttrSet(addr, "endpoint"),
					resource.TestCheckResourceAttrSet(addr, "external_port"),
					resource.TestCheckNoResourceAttr(addr, "organization"),
					resource.TestCheckNoResourceAttr(addr, "client_id"),
				),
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

func TestAccVPNGateway_moveFromTwin(t *testing.T) {
	cfg := vpnWireguardConfig(acctest.RandomName(), "10.241.0.0/16")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPNDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc_vpn_gateway.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "status", "active")
		}),
	})
}

func vpnCloudflareConfig(name, cidr string) string {
	return vpnVPCConfig(name, cidr) + `
variable "organization" {
  type      = string
  sensitive = true
}

variable "client_id" {
  type      = string
  sensitive = true
}

variable "client_secret" {
  type      = string
  sensitive = true
}

resource "lyngbak_vpc_vpn_gateway" "t" {
  vpc_id        = lyngbak_vpc.t.id
  kind          = "cloudflare"
  organization  = var.organization
  client_id     = var.client_id
  client_secret = var.client_secret
}
`
}

func checkAttrEqualsQuietly(addr, attr, want string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not found in state", addr)
		}
		if rs.Primary.Attributes[attr] != want {
			return fmt.Errorf("%s: %s does not match the configured value", addr, attr)
		}
		return nil
	}
}

func TestAccVPNGateway_cloudflare(t *testing.T) {
	org, id, secret := os.Getenv("CLOUDFLARE_WARP_ORGANIZATION"), os.Getenv("CLOUDFLARE_WARP_CLIENT_ID"), os.Getenv("CLOUDFLARE_WARP_CLIENT_SECRET")
	if org == "" || id == "" || secret == "" {
		t.Skip("source ~/.config/lyngbak/cloudflare-warp.env to set CLOUDFLARE_WARP_ORGANIZATION, CLOUDFLARE_WARP_CLIENT_ID and CLOUDFLARE_WARP_CLIENT_SECRET")
	}
	addr := "lyngbak_vpc_vpn_gateway.t"
	cfg := vpnCloudflareConfig(acctest.RandomName(), "10.242.0.0/16")
	vars := config.Variables{
		"organization":  config.StringVariable(org),
		"client_id":     config.StringVariable(id),
		"client_secret": config.StringVariable(secret),
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPNDestroyed,
		Steps: []resource.TestStep{
			{
				Config:          cfg,
				ConfigVariables: vars,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "client_secret")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "kind", "cloudflare"),
					checkAttrEqualsQuietly(addr, "organization", org),
					checkAttrEqualsQuietly(addr, "client_id", id),
					resource.TestCheckNoResourceAttr(addr, "endpoint"),
					resource.TestCheckNoResourceAttr(addr, "external_port"),
				),
			},
			{
				Config:                  cfg,
				ConfigVariables:         vars,
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts", "client_secret", "organization", "client_id"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d objects, want 1", len(states))
					}
					if states[0].Attributes["organization"] != org || states[0].Attributes["client_id"] != id {
						return fmt.Errorf("imported organization or client_id does not match the configured value")
					}
					return nil
				},
			},
		},
	})
}

func TestAccVPNGateway_tailscale(t *testing.T) {
	key := os.Getenv("TAILSCALE_AUTH_KEY")
	if key == "" {
		t.Skip("set TAILSCALE_AUTH_KEY to run the Tailscale gateway test")
	}
	addr := "lyngbak_vpc_vpn_gateway.t"
	cfg := vpnVPCConfig(acctest.RandomName(), "10.243.0.0/16") + `
variable "auth_key" {
  type      = string
  sensitive = true
}

resource "lyngbak_vpc_vpn_gateway" "t" {
  vpc_id   = lyngbak_vpc.t.id
  kind     = "tailscale"
  auth_key = var.auth_key
}
`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPNDestroyed,
		Steps: []resource.TestStep{
			{
				Config:          cfg,
				ConfigVariables: config.Variables{"auth_key": config.StringVariable(key)},
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "auth_key")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "kind", "tailscale"),
				),
			},
		},
	})
}
