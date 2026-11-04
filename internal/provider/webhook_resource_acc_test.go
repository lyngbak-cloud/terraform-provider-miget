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

func skipUnlessWebhooks(t *testing.T) {
	t.Helper()
	if os.Getenv("MIGET_ACC_WEBHOOKS") != "1" {
		t.Skip("set MIGET_ACC_WEBHOOKS=1 with a token that may manage webhooks")
	}
}

func webhookAccConfig(name, extra string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_webhook" "t" {
  name         = %q
  url          = "https://example.com/hooks/%s"
  event_filter = ["deploy_started", "deploy_ended"]
%s
}
`, name, name, extra)
}

func checkWebhookDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_webhook" && rs.Type != "miget_webhook" {
			continue
		}
		if _, err := c.Webhooks.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("webhook %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return nil
}

func TestAccWebhook_basic(t *testing.T) {
	skipUnlessWebhooks(t)
	addr := "lyngbak_webhook.t"
	name := acctest.RandomName()
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkWebhookDestroyed,
		Steps: []resource.TestStep{
			{
				Config: webhookAccConfig(name, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "secret")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestCheckResourceAttr(addr, "event_filter.#", "2"),
					resource.TestCheckResourceAttrSet(addr, "secret"),
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error { id = v; return nil }),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"secret"}},
			{
				Config: webhookAccConfig(name, "  enabled = false\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "enabled", "false"),
			},
			{
				PreConfig: func() {
					if _, err := acctest.Client(t).Webhooks.Update(context.Background(), id, &lyngbak.UpdateWebhookRequest{Enabled: lyngbak.Ptr(true)}); err != nil {
						t.Fatal(err)
					}
				},
				Config: webhookAccConfig(name, "  enabled = false\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "enabled", "false"),
			},
			{Config: webhookAccConfig(name, "  enabled = false\n"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
}

func TestAccWebhook_moveFromTwin(t *testing.T) {
	skipUnlessWebhooks(t)
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkWebhookDestroyed,
		Steps: acctest.MoveSteps(webhookAccConfig(name, ""), "lyngbak_webhook.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttrSet(addr, "secret")
		}),
	})
}
