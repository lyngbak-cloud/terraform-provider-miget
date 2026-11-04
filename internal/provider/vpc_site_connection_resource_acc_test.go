package provider_test

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func randomPSK(t *testing.T) string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func siteConnectionConfig(vpcName, cidr, name, psk string) string {
	return vpnVPCConfig(vpcName, cidr) + fmt.Sprintf(`
resource "lyngbak_vpc_site_connection" "t" {
  vpc_id       = lyngbak_vpc.t.id
  name         = %q
  remote_cidrs = ["198.51.100.0/24"]

  tunnels = [{
    remote_gateway = "203.0.113.10"
    psk            = %q
  }]
}
`, name, psk)
}

func TestAccVPCSiteConnection_basic(t *testing.T) {
	addr := "lyngbak_vpc_site_connection.t"
	name := acctest.RandomName()
	psk := randomPSK(t)
	cfg := siteConnectionConfig(acctest.RandomName(), "10.248.0.0/16", name, psk)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPNDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "tunnels", "0", "psk")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "peer_kind", "aws"),
					resource.TestCheckResourceAttr(addr, "remote_cidrs.0", "198.51.100.0/24"),
					resource.TestCheckResourceAttr(addr, "tunnels.#", "1"),
					resource.TestCheckResourceAttr(addr, "tunnels.0.remote_gateway", "203.0.113.10"),
					checkAttrEqualsQuietly(addr, "tunnels.0.psk", psk),
					resource.TestCheckResourceAttrSet(addr, "public_ip"),
					resource.TestCheckResourceAttrPair(addr, "vpc_id", "lyngbak_vpc.t", "id"),
				),
			},
			{
				Config:   cfg,
				PlanOnly: true,
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts", "tunnels.0.psk"},
			},
		},
	})
}

func TestAccVPCSiteConnection_moveFromTwin(t *testing.T) {
	cfg := siteConnectionConfig(acctest.RandomName(), "10.249.0.0/16", acctest.RandomName(), randomPSK(t))
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPNDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc_site_connection.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "status", "active")
		}),
	})
}

func TestAccVPCSiteConnection_two(t *testing.T) {
	cfg := siteConnectionConfig(acctest.RandomName(), "10.250.0.0/16", acctest.RandomName(), randomPSK(t)) + fmt.Sprintf(`
resource "lyngbak_vpc_site_connection" "u" {
  vpc_id       = lyngbak_vpc.t.id
  name         = %q
  remote_cidrs = ["198.51.101.0/24"]

  tunnels = [{
    remote_gateway = "203.0.113.11"
    psk            = %q
  }]

  depends_on = [lyngbak_vpc_site_connection.t]
}
`, acctest.RandomName(), randomPSK(t))
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPNDestroyed,
		Steps: []resource.TestStep{{
			Config: cfg,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("lyngbak_vpc_site_connection.u", "status", "active"),
				resource.TestCheckResourceAttrPair("lyngbak_vpc_site_connection.t", "public_ip", "lyngbak_vpc_site_connection.u", "public_ip"),
			),
		}},
	})
}
