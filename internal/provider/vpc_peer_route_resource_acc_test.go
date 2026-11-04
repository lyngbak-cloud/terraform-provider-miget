package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func vpcPeerRouteConfig(vpcName, cidr, route string) string {
	return vpnWireguardConfig(vpcName, cidr) + fmt.Sprintf(`
resource "lyngbak_vpc_peer_route" "t" {
  vpc_id       = lyngbak_vpc_vpn_gateway.t.vpc_id
  cidr         = %q
  gateway_kind = "wireguard"
  description  = "acceptance route"
}
`, route)
}

func TestAccVPCPeerRoute_basic(t *testing.T) {
	addr := "lyngbak_vpc_peer_route.t"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPNDestroyed,
		Steps: []resource.TestStep{
			{
				Config: vpcPeerRouteConfig(acctest.RandomName(), "10.246.0.0/16", "192.168.77.0/24"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "applied"),
					resource.TestCheckResourceAttr(addr, "cidr", "192.168.77.0/24"),
					resource.TestCheckResourceAttr(addr, "gateway_kind", "wireguard"),
					resource.TestCheckResourceAttr(addr, "description", "acceptance route"),
					resource.TestCheckResourceAttrPair(addr, "vpc_id", "lyngbak_vpc.t", "id"),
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

func TestAccVPCPeerRoute_moveFromTwin(t *testing.T) {
	cfg := vpcPeerRouteConfig(acctest.RandomName(), "10.247.0.0/16", "192.168.78.0/24")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPNDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc_peer_route.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "status", "applied")
		}),
	})
}
