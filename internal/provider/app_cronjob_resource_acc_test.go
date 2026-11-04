package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func appCronjobConfig(name, command, schedule string) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_app_cronjob" "t" {
  app_id   = lyngbak_app.a.id
  label    = %q
  command  = %q
  schedule = %q
}
`, name, command, schedule)
}

func TestAccAppCronjob_basic(t *testing.T) {
	addr := "lyngbak_app_cronjob.t"
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appCronjobConfig(name, "echo one", "*/30 * * * *"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "command", "echo one"),
					resource.TestCheckResourceAttr(addr, "schedule", "*/30 * * * *"),
					resource.TestCheckResourceAttrSet(addr, "status"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importProjectChildID(addr),
			},
			{
				Config: appCronjobConfig(name, "echo two", "*/30 * * * *"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "command", "echo two"),
			},
			{
				Config: appCronjobConfig(name, "echo two", "0 * * * *"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "schedule", "0 * * * *"),
			},
		},
	})
}

func TestAccAppCronjob_moveFromTwin(t *testing.T) {
	cfg := appCronjobConfig(acctest.RandomName(), "echo moved", "*/30 * * * *")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkAppDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_app_cronjob.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "command", "echo moved")
		}),
	})
}
