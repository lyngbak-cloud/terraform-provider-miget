package provider_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func vpnUserConfig(vpcName, cidr, userName string) string {
	return vpnWireguardConfig(vpcName, cidr) + fmt.Sprintf(`
resource "lyngbak_vpc_vpn_user" "t" {
  vpc_id = lyngbak_vpc_vpn_gateway.t.vpc_id
  name   = %q

  lifecycle {
    replace_triggered_by = [lyngbak_vpc_vpn_gateway.t.id]
  }
}
`, userName)
}

func checkVPNUserConfigShape(s *terraform.State) error {
	gw, ok := s.RootModule().Resources["lyngbak_vpc_vpn_gateway.t"]
	if !ok {
		return fmt.Errorf("gateway not found in state")
	}
	user, ok := s.RootModule().Resources["lyngbak_vpc_vpn_user.t"]
	if !ok {
		return fmt.Errorf("user not found in state")
	}
	cfg := user.Primary.Attributes["config"]
	endpoint := gw.Primary.Attributes["endpoint"] + ":" + gw.Primary.Attributes["external_port"]
	switch {
	case !strings.Contains(cfg, "[Interface]"):
		return fmt.Errorf("config has no [Interface] section")
	case !strings.Contains(cfg, "[Peer]"):
		return fmt.Errorf("config has no [Peer] section")
	case !strings.Contains(cfg, "Endpoint = "+endpoint):
		return fmt.Errorf("config does not name the gateway endpoint %s", endpoint)
	case !strings.Contains(cfg, "Address = "+user.Primary.Attributes["allocated_v4"]):
		return fmt.Errorf("config does not carry the allocated address")
	}
	return nil
}

func TestAccVPNUser_basic(t *testing.T) {
	addr := "lyngbak_vpc_vpn_user.t"
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPNDestroyed,
		Steps: []resource.TestStep{
			{
				Config: vpnUserConfig(acctest.RandomName(), "10.244.0.0/16", name),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "config")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "config_filename", name+".conf"),
					resource.TestCheckResourceAttrPair(addr, "vpc_id", "lyngbak_vpc.t", "id"),
					resource.TestCheckResourceAttrSet(addr, "allocated_v4"),
					resource.TestCheckResourceAttrSet(addr, "public_key"),
					checkVPNUserConfigShape,
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts", "config", "config_filename"},
			},
		},
	})
}

func TestAccVPNUser_moveFromTwin(t *testing.T) {
	cfg := vpnUserConfig(acctest.RandomName(), "10.245.0.0/16", acctest.RandomName())
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPNDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc_vpn_user.t", func(addr string) resource.TestCheckFunc {
			return resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "status", "active"),
				resource.TestCheckResourceAttrSet(addr, "config"),
			)
		}),
	})
}
