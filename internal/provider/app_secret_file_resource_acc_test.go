package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func appSecretFileConfig(name, text string) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_app_secret_file" "t" {
  app_id   = lyngbak_app.a.id
  filename = "/app/tfacc.txt"
  text     = %q
}
`, text)
}

func TestAccAppSecretFile_basic(t *testing.T) {
	addr := "lyngbak_app_secret_file.t"
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appSecretFileConfig(name, "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "text")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "text", "one"),
					resource.TestCheckResourceAttr(addr, "filename", "/app/tfacc.txt"),
					resource.TestCheckResourceAttrSet(addr, "name"),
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
				ImportStateIdFunc:       importSecretFileByFilename(addr, "app_id"),
				ImportStateVerifyIgnore: []string{"text"},
			},
			{
				Config: appSecretFileConfig(name, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
						acctest.ExpectSensitive(addr, "text"),
					},
				},
				Check: resource.TestCheckResourceAttr(addr, "text", "two"),
			},
		},
	})
}

func TestAccAppSecretFile_moveFromTwin(t *testing.T) {
	cfg := appSecretFileConfig(acctest.RandomName(), "moved")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkAppDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_app_secret_file.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "text", "moved")
		}),
	})
}
