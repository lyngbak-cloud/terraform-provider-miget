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

func skipUnlessLogReceivers(t *testing.T) {
	t.Helper()
	if os.Getenv("MIGET_ACC_LOG_RECEIVERS") != "1" {
		t.Skip("set MIGET_ACC_LOG_RECEIVERS=1 with a personal token that may manage log receivers")
	}
}

func logReceiverAccConfig(name, extra string) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_log_receiver" "t" {
  name       = %q
  enabled    = false
  default_on = false
  settings = {
    index = "tfacc-{app}"
  }
  credentials = {
    type     = "basic"
    username = "tfacc"
    password = "tfacc-password"
  }
%s
}
`, name, extra)
}

func checkLogReceiverDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_log_receiver" && rs.Type != "miget_log_receiver" {
			continue
		}
		if _, err := c.LogReceivers.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("log receiver %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return checkAppDestroyed(s)
}

func TestAccLogReceiver_basic(t *testing.T) {
	skipUnlessLogReceivers(t)
	addr := "lyngbak_log_receiver.t"
	name := acctest.RandomName()
	public := "  endpoint = \"https://example.com/tfacc\"\n"
	private := "  target_app_id = lyngbak_app.a.id\n  target_port   = 5000\n  target_scheme = \"http\"\n"
	switches := "  projects = { (lyngbak_project.p.id) = \"on\" }\n  apps     = { (lyngbak_app.a.id) = \"off\" }\n"
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkLogReceiverDestroyed,
		Steps: []resource.TestStep{
			{
				Config: logReceiverAccConfig(name, public+switches),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply:             []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "credentials", "password")},
					PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "projects.%", "1"),
					resource.TestCheckResourceAttr(addr, "apps.%", "1"),
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error { id = v; return nil }),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"credentials.username", "credentials.password", "projects", "apps"}},
			{
				Config:           logReceiverAccConfig(name, private),
				ConfigPlanChecks: expectAction(addr, plancheck.ResourceActionUpdate),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "endpoint"),
					resource.TestCheckResourceAttr(addr, "target_port", "5000"),
				),
			},
			{
				Config:           logReceiverAccConfig(name, public),
				ConfigPlanChecks: expectAction(addr, plancheck.ResourceActionUpdate),
				Check:            resource.TestCheckNoResourceAttr(addr, "target_app_id"),
			},
			{
				PreConfig: func() {
					if err := acctest.Client(t).LogReceivers.Delete(context.Background(), id); err != nil {
						t.Fatal(err)
					}
				},
				Config:           logReceiverAccConfig(name, public),
				ConfigPlanChecks: expectAction(addr, plancheck.ResourceActionCreate),
			},
		},
	})
}

func TestAccLogReceiver_moveFromTwin(t *testing.T) {
	skipUnlessLogReceivers(t)
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkLogReceiverDestroyed,
		Steps: acctest.MoveSteps(logReceiverAccConfig(name, "  endpoint = \"https://example.com/tfacc\"\n"), "lyngbak_log_receiver.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttrSet(addr, "credentials.password")
		}),
	})
}
