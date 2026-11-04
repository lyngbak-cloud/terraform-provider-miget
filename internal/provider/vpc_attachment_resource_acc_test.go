package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func vpcAttachmentVPCBlock(vpcName, cidr string) string {
	return fmt.Sprintf(`
resource "lyngbak_vpc" "v" {
  name        = %q
  region_code = "eu-east-1"
  cidr_v4     = %q
}
`, vpcName, cidr)
}

func vpcAttachmentAppConfig(name, cidr string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}

resource "lyngbak_app" "a" {
  service_name     = %q
  label            = %q
  project_id       = lyngbak_project.p.id
  resource_id      = %q
  ram_size         = 128
  cpu_size         = 0.1
  wait_for_running = true

  deployment = {
    method    = "container_registry"
    image_url = "docker.io/hashicorp/http-echo"
    tag       = "1.0"
    args      = ["-listen=:5000", "-text=hello"]
  }
}
`, name, name, name, acctest.ResourceID()) + vpcAttachmentVPCBlock(name, cidr) + `
resource "lyngbak_vpc_attachment" "t" {
  vpc_id          = lyngbak_vpc.v.id
  subnet_id       = lyngbak_vpc.v.default_subnet_id
  attachable_type = "App"
  attachable_id   = lyngbak_app.a.id
}
`
}

func vpcAttachmentStaticIPConfig(name, cidr, marker string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}

resource "lyngbak_app" "a" {
  service_name     = %q
  label            = %q
  project_id       = lyngbak_project.p.id
  resource_id      = %q
  ram_size         = 128
  cpu_size         = 0.1
  wait_for_running = true
  scaling          = { replicas = 1 }
  env              = { MARKER = %q }

  deployment = {
    method    = "container_registry"
    image_url = "docker.io/hashicorp/http-echo"
    tag       = "1.0"
    args      = ["-listen=:5000", "-text=hello"]
  }
}
`, name, name, name, acctest.ResourceID(), marker) + vpcAttachmentVPCBlock(name, cidr) + `
resource "lyngbak_vpc_attachment" "t" {
  vpc_id          = lyngbak_vpc.v.id
  subnet_id       = lyngbak_vpc.v.default_subnet_id
  attachable_type = "App"
  attachable_id   = lyngbak_app.a.id
  static_ip       = true
}
`
}

func vpcAttachmentAddonConfig(name, cidr string) string {
	return appAddonConfig(name, 0.5, "16") + vpcAttachmentVPCBlock(name, cidr) + `
resource "lyngbak_vpc_attachment" "t" {
  vpc_id          = lyngbak_vpc.v.id
  subnet_id       = lyngbak_vpc.v.default_subnet_id
  attachable_type = "Addon"
  attachable_id   = lyngbak_app_addon.t.uuid
}
`
}

func checkVPCAttachmentDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_vpc_attachment" && rs.Type != "miget_vpc_attachment" {
			continue
		}
		parts := strings.SplitN(rs.Primary.ID, "/", 2)
		if len(parts) != 2 {
			return fmt.Errorf("unexpected attachment id %q", rs.Primary.ID)
		}
		if _, err := c.VPCs.GetAttachment(context.Background(), parts[0], parts[1]); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("attachment %s still exists: %v", rs.Primary.ID, err)
		}
	}
	if err := checkVPCDestroyed(s); err != nil {
		return err
	}
	return checkAppAddonDestroyed(s)
}

func TestAccVPCAttachment_app(t *testing.T) {
	addr := "lyngbak_vpc_attachment.t"
	name := acctest.RandomName()
	cfg := vpcAttachmentAppConfig(name, "10.233.0.0/16")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPCAttachmentDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "attachable_type", "App"),
					resource.TestCheckResourceAttrPair(addr, "attachable_id", "lyngbak_app.a", "id"),
					resource.TestCheckResourceAttrPair(addr, "subnet_id", "lyngbak_vpc.v", "default_subnet_id"),
					resource.TestCheckResourceAttrPair(addr, "vpc_id", "lyngbak_vpc.v", "id"),
					resource.TestCheckResourceAttrSet(addr, "workload_name"),
					resource.TestCheckResourceAttrSet(addr, "fqdn"),
				),
			},
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
						plancheck.ExpectResourceAction("lyngbak_app.a", plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop),
					},
				},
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

func TestAccVPCAttachment_addon(t *testing.T) {
	addr := "lyngbak_vpc_attachment.t"
	name := acctest.RandomName()
	cfg := vpcAttachmentAddonConfig(name, "10.234.0.0/16")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPCAttachmentDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "attachable_type", "Addon"),
					resource.TestCheckResourceAttrSet(addr, "attachable_id"),
					resource.TestCheckResourceAttrSet(addr, "workload_name"),
					resource.TestCheckResourceAttrSet(addr, "fqdn"),
				),
			},
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectEmptyPlan(),
						plancheck.ExpectResourceAction("lyngbak_app_addon.t", plancheck.ResourceActionNoop),
					},
				},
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

func TestAccVPCAttachment_moveFromTwin(t *testing.T) {
	cfg := vpcAttachmentAppConfig(acctest.RandomName(), "10.236.0.0/16")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPCAttachmentDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc_attachment.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "status", "active")
		}),
	})
}

var ipv4Address = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)

func checkStableAttr(addr, attr string, seen *string) resource.TestCheckFunc {
	return resource.TestCheckResourceAttrWith(addr, attr, func(v string) error {
		if *seen == "" {
			*seen = v
			return nil
		}
		if v != *seen {
			return fmt.Errorf("%s.%s changed from %s to %s", addr, attr, *seen, v)
		}
		return nil
	})
}

func TestAccVPCAttachment_staticIP(t *testing.T) {
	addr := "lyngbak_vpc_attachment.t"
	name := acctest.RandomName()
	cidr := "10.237.0.0/16"
	var address string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkVPCAttachmentDestroyed,
		Steps: []resource.TestStep{
			{
				Config: vpcAttachmentStaticIPConfig(name, cidr, "one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "static_ip", "true"),
					resource.TestMatchResourceAttr(addr, "address_v4", ipv4Address),
					resource.TestCheckResourceAttrSet(addr, "fqdn"),
					checkStableAttr(addr, "address_v4", &address),
				),
			},
			{
				Config: vpcAttachmentStaticIPConfig(name, cidr, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("lyngbak_app.a", plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "static_ip", "true"),
					resource.TestMatchResourceAttr(addr, "address_v4", ipv4Address),
					checkStableAttr(addr, "address_v4", &address),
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

func TestAccVPCAttachment_staticIPMoveFromTwin(t *testing.T) {
	cfg := vpcAttachmentStaticIPConfig(acctest.RandomName(), "10.238.0.0/16", "one")
	var address string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkVPCAttachmentDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_vpc_attachment.t", func(addr string) resource.TestCheckFunc {
			return resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, "status", "active"),
				resource.TestCheckResourceAttr(addr, "static_ip", "true"),
				resource.TestMatchResourceAttr(addr, "address_v4", ipv4Address),
				checkStableAttr(addr, "address_v4", &address),
			)
		}),
	})
}
