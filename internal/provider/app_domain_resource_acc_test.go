package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func appDomainConfig(name, domain string) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_app_domain" "t" {
  app_id = lyngbak_app.a.id
  name   = %q
}
`, domain)
}

func TestAccAppDomain_basic(t *testing.T) {
	addr := "lyngbak_app_domain.t"
	name := acctest.RandomName()
	first, second := acctest.RandomName()+".example.com", acctest.RandomName()+".example.com"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appDomainConfig(name, first),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", first),
					resource.TestCheckResourceAttrSet(addr, "verification_status"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateIdFunc:       importProjectChildID(addr),
				ImportStateVerifyIgnore: []string{"verification_status"},
			},
			{
				Config: appDomainConfig(name, second),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttr(addr, "name", second),
			},
		},
	})
}

func TestAccAppDomain_moveFromTwin(t *testing.T) {
	domain := acctest.RandomName() + ".example.com"
	cfg := appDomainConfig(acctest.RandomName(), domain)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkAppDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_app_domain.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "name", domain)
		}),
	})
}
