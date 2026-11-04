package provider_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func appEnvVarConfig(name, value string) string {
	return testAccAppConfig(name) + fmt.Sprintf(`
resource "lyngbak_app_env_var" "t" {
  app_id = lyngbak_app.a.id
  key    = "TFACC_KEY"
  value  = %q
}
`, value)
}

func TestAccAppEnvVar_basic(t *testing.T) {
	addr := "lyngbak_app_env_var.t"
	name := acctest.RandomName()
	var appID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appEnvVarConfig(name, "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "value")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "value", "one"),
					resource.TestCheckResourceAttrWith(addr, "app_id", func(v string) error {
						appID = v
						return nil
					}),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importProjectChildID(addr),
			},
			{
				Config: appEnvVarConfig(name, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "value", "two"),
			},
			{
				PreConfig: func() {
					if err := acctest.Client(t).Vars.Update(context.Background(), appID, &lyngbak.UpdateAppVarRequest{Key: "TFACC_KEY", Value: "changed"}); err != nil {
						t.Fatal(err)
					}
				},
				Config: appEnvVarConfig(name, "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "value", "two"),
			},
		},
	})
}

func TestAccAppEnvVar_moveFromTwin(t *testing.T) {
	cfg := appEnvVarConfig(acctest.RandomName(), "moved")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkAppDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_app_env_var.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "value", "moved")
		}),
	})
}
