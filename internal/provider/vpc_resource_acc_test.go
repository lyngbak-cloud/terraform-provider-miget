package provider_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func vpcConfig(name, label, cidr string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_vpc" "t" {
  name        = %q
  label       = %q
  region_code = "eu-east-1"
  cidr_v4     = %q
}
`, name, label, cidr)
}

func checkVPCDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	ctx := context.Background()
	for _, rs := range s.RootModule().Resources {
		switch rs.Type {
		case "lyngbak_vpc", "miget_vpc":
			if _, err := c.VPCs.Get(ctx, rs.Primary.ID); !lyngbak.IsNotFound(err) {
				return fmt.Errorf("VPC %s still exists: %v", rs.Primary.ID, err)
			}
			if def := rs.Primary.Attributes["default_subnet_id"]; def != "" {
				if _, err := c.VPCs.GetSubnet(ctx, rs.Primary.ID, def); !lyngbak.IsNotFound(err) {
					return fmt.Errorf("default subnet %s still exists: %v", def, err)
				}
			}
		case "lyngbak_vpc_subnet", "miget_vpc_subnet":
			vpc := rs.Primary.Attributes["vpc_id"]
			subnet := rs.Primary.ID[len(vpc)+1:]
			if _, err := c.VPCs.GetSubnet(ctx, vpc, subnet); !lyngbak.IsNotFound(err) {
				return fmt.Errorf("subnet %s still exists: %v", rs.Primary.ID, err)
			}
		}
	}
	return nil
}

func TestAccVPC_basic(t *testing.T) {
	addr := "lyngbak_vpc.t"
	name := acctest.RandomName()
	cidr := "10.231.0.0/16"
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPCDestroyed,
		Steps: []resource.TestStep{
			{
				Config: vpcConfig(name, "first", cidr),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "label", "first"),
					resource.TestCheckResourceAttr(addr, "region_code", "eu-east-1"),
					resource.TestCheckResourceAttr(addr, "cidr_v4", cidr),
					resource.TestCheckResourceAttrSet(addr, "cidr_v6"),
					resource.TestCheckResourceAttrSet(addr, "default_subnet_id"),
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
						id = v
						return nil
					}),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config: vpcConfig(name, "second", cidr),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "label", "second"),
			},
			{
				PreConfig: func() {
					if _, err := acctest.Client(t).VPCs.Update(context.Background(), id, &lyngbak.UpdateVPCRequest{Label: "drift"}); err != nil {
						t.Fatal(err)
					}
				},
				Config: vpcConfig(name, "second", cidr),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "label", "second"),
			},
		},
	})
}

func TestAccVPC_moveFromTwin(t *testing.T) {
	cfg := vpcConfig(acctest.RandomName(), "move", "10.234.0.0/16")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPCDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc.t", func(addr string) resource.TestCheckFunc {
			return resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "status", "active"),
				resource.TestCheckResourceAttrSet(addr, "default_subnet_id"),
			)
		}),
	})
}

func TestAccVPCDataSource(t *testing.T) {
	name := acctest.RandomName()
	cfg := fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_vpc" "t" {
  name        = %q
  label       = "data"
  region_code = "eu-east-1"
}

data "lyngbak_vpc" "by_name" {
  name = lyngbak_vpc.t.name
}

data "lyngbak_vpc" "by_id" {
  id = lyngbak_vpc.t.id
}
`, name)
	var checks []resource.TestCheckFunc
	for _, ds := range []string{"data.lyngbak_vpc.by_name", "data.lyngbak_vpc.by_id"} {
		for _, a := range []string{"id", "name", "label", "region_code", "cidr_v4", "cidr_v6", "status", "resolver_v4", "vpn_pool_v4", "default_subnet_id"} {
			checks = append(checks, resource.TestCheckResourceAttrPair(ds, a, "lyngbak_vpc.t", a))
		}
	}
	checks = append(checks, resource.TestCheckResourceAttr("lyngbak_vpc.t", "cidr_v4", "10.224.0.0/16"))
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPCDestroyed,
		Steps: []resource.TestStep{{
			Config: cfg,
			Check:  resource.ComposeAggregateTestCheckFunc(checks...),
		}},
	})
}
