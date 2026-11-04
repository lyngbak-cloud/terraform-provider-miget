package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func projectSecretFileConfig(project, filename, text string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}
`, project) + projectSecretFileResource("lyngbak_project.p.id", filename, text)
}

func projectSecretFileResource(projectRef, filename, text string) string {
	return fmt.Sprintf(`
resource "lyngbak_project_secret_file" "t" {
  project_id = %s
  filename   = %q
  text       = %q
}
`, projectRef, filename, text)
}

func TestAccProjectSecretFile_basic(t *testing.T) {
	addr := "lyngbak_project_secret_file.t"
	project := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed,
		Steps: []resource.TestStep{
			{
				Config: projectSecretFileConfig(project, "/etc/tfacc/one.txt", "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "text")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(addr, "name"),
					resource.TestCheckResourceAttr(addr, "filename", "/etc/tfacc/one.txt"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       importProjectChildID(addr),
				ImportStateVerifyIgnore: []string{"text"},
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       importSecretFileByFilename(addr, "project_id"),
				ImportStateVerifyIgnore: []string{"text"},
			},
			{
				Config: projectSecretFileConfig(project, "/etc/tfacc/one.txt", "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "text", "two"),
			},
			{
				Config: projectSecretFileConfig(project, "/etc/tfacc/other.txt", "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttr(addr, "filename", "/etc/tfacc/other.txt"),
			},
		},
	})
}

func TestAccProjectSecretFile_moveFromTwin(t *testing.T) {
	cfg := projectSecretFileConfig(acctest.RandomName(), "/etc/tfacc/moved.txt", "moved")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkProjectDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_project_secret_file.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "filename", "/etc/tfacc/moved.txt")
		}),
	})
}
