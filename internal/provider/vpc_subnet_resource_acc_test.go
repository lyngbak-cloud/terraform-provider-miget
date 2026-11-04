package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func vpcSubnetConfig(vpcName, vpcCIDR, subnetName, subnetCIDR string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_vpc" "t" {
  name        = %q
  region_code = "eu-east-1"
  cidr_v4     = %q
}

resource "lyngbak_vpc_subnet" "t" {
  vpc_id  = lyngbak_vpc.t.id
  name    = %q
  cidr_v4 = %q
}
`, vpcName, vpcCIDR, subnetName, subnetCIDR)
}

func TestAccVPCSubnet_basic(t *testing.T) {
	addr := "lyngbak_vpc_subnet.t"
	vpc := acctest.RandomName()
	subnet := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPCDestroyed,
		Steps: []resource.TestStep{
			{
				Config: vpcSubnetConfig(vpc, "10.232.0.0/16", subnet, "10.232.16.0/24"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "name", subnet),
					resource.TestCheckResourceAttr(addr, "family", "dual"),
					resource.TestCheckResourceAttr(addr, "public", "true"),
					resource.TestCheckResourceAttr(addr, "cidr_v4", "10.232.16.0/24"),
					resource.TestCheckResourceAttrSet(addr, "cidr_v6"),
					resource.TestCheckResourceAttrSet(addr, "gateway_v4"),
					resource.TestCheckResourceAttrPair(addr, "vpc_id", "lyngbak_vpc.t", "id"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config: vpcSubnetConfig(vpc, "10.232.0.0/16", subnet, "10.232.17.0/24"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace),
						plancheck.ExpectResourceAction("lyngbak_vpc.t", plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "cidr_v4", "10.232.17.0/24"),
				),
			},
		},
	})
}

func TestAccVPCSubnet_moveFromTwin(t *testing.T) {
	cfg := vpcSubnetConfig(acctest.RandomName(), "10.235.0.0/16", acctest.RandomName(), "10.235.16.0/24")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPCDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc_subnet.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "status", "active")
		}),
	})
}
