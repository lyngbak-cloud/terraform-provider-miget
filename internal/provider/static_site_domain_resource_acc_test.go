package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func staticSiteDomainConfig(name, domain string) string {
	return staticSiteAccConfig(name, name, "    source_type = \"zip\"") + fmt.Sprintf(`
resource "lyngbak_static_site_domain" "t" {
  static_site_id = lyngbak_static_site.t.id
  name           = %q
}
`, domain)
}

func TestAccStaticSiteDomain_basic(t *testing.T) {
	skipUnlessStaticSites(t)
	addr := "lyngbak_static_site_domain.t"
	name := acctest.RandomName()
	first, second := acctest.RandomName()+".example.com", acctest.RandomName()+".example.com"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkStaticSiteDestroyed,
		Steps: []resource.TestStep{
			{
				Config: staticSiteDomainConfig(name, first),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", first),
					resource.TestCheckResourceAttrSet(addr, "verification_status"),
					resource.TestCheckResourceAttrPair(addr, "static_site_id", "lyngbak_static_site.t", "id"),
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
				Config: staticSiteDomainConfig(name, second),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttr(addr, "name", second),
			},
		},
	})
}

func TestAccStaticSiteDomain_moveFromTwin(t *testing.T) {
	skipUnlessStaticSites(t)
	domain := acctest.RandomName() + ".example.com"
	cfg := staticSiteDomainConfig(acctest.RandomName(), domain)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkStaticSiteDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_static_site_domain.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "name", domain)
		}),
	})
}
