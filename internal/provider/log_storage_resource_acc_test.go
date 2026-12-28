package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func logStorageAccConfig(name, value string) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_log_storage" "t" {
  scope    = "app"
  scope_id = lyngbak_app.a.id
  value    = %q
}
`, value)
}

func TestAccLogStorage_basic(t *testing.T) {
	skipUnlessLogReceivers(t)
	addr := "lyngbak_log_storage.t"
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config:           logStorageAccConfig(name, "off"),
				ConfigPlanChecks: expectAction(addr, plancheck.ResourceActionCreate),
				Check:            resource.TestCheckResourceAttr(addr, "value", "off"),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{
				Config:           logStorageAccConfig(name, "on"),
				ConfigPlanChecks: expectAction(addr, plancheck.ResourceActionUpdate),
				Check:            resource.TestCheckResourceAttr(addr, "value", "on"),
			},
			{Config: testAccAppConfig(name)},
		},
	})
}
