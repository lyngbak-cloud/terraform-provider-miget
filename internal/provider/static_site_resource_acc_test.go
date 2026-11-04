package provider_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func skipUnlessStaticSites(t *testing.T) {
	t.Helper()
	if os.Getenv("MIGET_ACC_STATIC_SITES") != "1" {
		t.Skip("the API creates static sites in the token owner's default workspace, so the token's default workspace must be MIGET_WORKSPACE_ID; set MIGET_ACC_STATIC_SITES=1")
	}
}

func staticSiteAccConfig(name, label, deployment string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "t" {
  name = %q
}

resource "lyngbak_static_site" "t" {
  name       = %q
  label      = %q
  project_id = lyngbak_project.t.id
  deployment = {
%s
  }
}
`, name, name, label, deployment)
}

func checkStaticSiteDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_static_site" && rs.Type != "miget_static_site" {
			continue
		}
		if _, err := c.StaticSites.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("static site %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return checkProjectDestroyed(s)
}

func TestAccStaticSite_basic(t *testing.T) {
	skipUnlessStaticSites(t)
	addr := "lyngbak_static_site.t"
	name := acctest.RandomName()
	sftp := "    source_type = \"sftp\""
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkStaticSiteDestroyed,
		Steps: []resource.TestStep{
			{
				Config: staticSiteAccConfig(name, name, sftp),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "label", name),
					resource.TestCheckResourceAttr(addr, "region", "eu-east-1"),
					resource.TestCheckResourceAttr(addr, "state", "assigned"),
					resource.TestCheckResourceAttr(addr, "deployment.source_type", "sftp"),
					resource.TestCheckResourceAttr(addr, "deployment.spa_mode", "false"),
					resource.TestCheckResourceAttr(addr, "sftp_username", name),
					resource.TestCheckResourceAttrSet(addr, "sftp_endpoint"),
					resource.TestCheckResourceAttrSet(addr, "url"),
					resource.TestCheckResourceAttrPair(addr, "project_id", "lyngbak_project.t", "id"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts", "build_env"},
			},
			{
				Config: staticSiteAccConfig(name, name+"-renamed", sftp+"\n    spa_mode = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "label", name+"-renamed"),
					resource.TestCheckResourceAttr(addr, "deployment.spa_mode", "true"),
				),
			},
			{
				Config:           staticSiteAccConfig(name, name+"-renamed", sftp+"\n    spa_mode = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
	})
}

func TestAccStaticSite_moveFromTwin(t *testing.T) {
	skipUnlessStaticSites(t)
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkStaticSiteDestroyed,
		Steps: acctest.MoveSteps(staticSiteAccConfig(name, name, "    source_type = \"zip\""), "lyngbak_static_site.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "deployment.source_type", "zip")
		}),
	})
}
