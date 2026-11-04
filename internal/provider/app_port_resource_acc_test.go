package provider_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func appPortConfig(name string, port int, public bool) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_app_port" "t" {
  app_id        = lyngbak_app.a.id
  internal_port = %d
  protocol      = "tcp"
  public        = %t
}
`, port, public)
}

func TestAccAppPort_basic(t *testing.T) {
	addr := "lyngbak_app_port.t"
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config:      appPortConfig(name, 5000, false),
				ExpectError: regexp.MustCompile(`Fixed port`),
			},
			{
				Config: appPortConfig(name, 8080, false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "internal_port", "8080"),
					resource.TestCheckResourceAttr(addr, "public", "false"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importProjectChildID(addr),
			},
			{
				Config: appPortConfig(name, 8080, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "public", "true"),
					resource.TestCheckResourceAttrSet(addr, "public_endpoint"),
				),
			},
			{
				Config: appPortConfig(name, 8081, true),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "internal_port", "8081"),
			},
		},
	})
}

func TestAccAppPort_moveFromTwin(t *testing.T) {
	cfg := appPortConfig(acctest.RandomName(), 8080, false)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkAppDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_app_port.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "internal_port", "8080")
		}),
	})
}
