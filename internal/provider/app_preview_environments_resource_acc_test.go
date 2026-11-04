package provider_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func previewAccConfig(name, extra string) string {
	body := fmt.Sprintf("\nresource \"lyngbak_app_preview_environments\" \"t\" {\n  app_id = %%s\n%s}\n", extra)
	if id := os.Getenv("MIGET_ACC_PREVIEW_APP_ID"); id != "" {
		return "\nprovider \"lyngbak\" {}\n" + fmt.Sprintf(body, strconv.Quote(id))
	}
	return testAccAppConfig(name) + fmt.Sprintf(body, "lyngbak_app.a.id")
}

func checkPreviewDestroyed(s *terraform.State) error {
	if os.Getenv("MIGET_ACC_PREVIEW_APP_ID") == "" {
		return checkAppDestroyed(s)
	}
	return checkPreviewDisabled(s)
}

func checkPreviewDisabled(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_app_preview_environments" && rs.Type != "miget_app_preview_environments" {
			continue
		}
		cfg, err := c.PreviewEnvironments.GetConfig(context.Background(), rs.Primary.ID)
		if lyngbak.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		if cfg.Enabled {
			return fmt.Errorf("preview environments of %s still enabled", rs.Primary.ID)
		}
	}
	return nil
}

func TestAccAppPreviewEnvironments_basic(t *testing.T) {
	name := acctest.RandomName()
	addr := "lyngbak_app_preview_environments.t"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkPreviewDestroyed,
		Steps: []resource.TestStep{
			{
				Config: previewAccConfig(name, "  enabled = true\n  trigger_mode = \"pull_request\"\n  retention_days = 7\n  clone_variables = true\n"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "id", addr, "app_id"),
					resource.TestCheckResourceAttr(addr, "enabled", "true"),
					resource.TestCheckResourceAttr(addr, "resource_mode", "parent"),
					resource.TestCheckResourceAttr(addr, "trigger_mode", "pull_request"),
					resource.TestCheckResourceAttr(addr, "retention_days", "7"),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{
				Config: previewAccConfig(name, "  enabled = true\n  trigger_mode = \"every_branch\"\n  retention_days = 3\n  clone_variables = false\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "trigger_mode", "every_branch"),
					resource.TestCheckResourceAttr(addr, "comment_on_github", "false"),
					resource.TestCheckResourceAttr(addr, "retention_days", "3"),
					resource.TestCheckResourceAttr(addr, "clone_variables", "false"),
				),
			},
			{
				Config:           previewAccConfig(name, "  enabled = true\n  trigger_mode = \"every_branch\"\n  retention_days = 3\n  clone_variables = false\n"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config: previewAccConfig(name, "  enabled = false\n"),
				Check:  resource.TestCheckResourceAttr(addr, "enabled", "false"),
			},
		},
	})
}

func TestAccAppPreviewEnvironments_moveFromTwin(t *testing.T) {
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkPreviewDestroyed,
		Steps: acctest.MoveSteps(previewAccConfig(name, "  enabled = true\n"), "lyngbak_app_preview_environments.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "enabled", "true")
		}),
	})
}
