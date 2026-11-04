package provider_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func stackAccConfig(name, label, compose, extra string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "t" {
  name = %q
}

resource "lyngbak_stack" "t" {
  repository_url = "https://github.com/deployable-sh/stacks"
  branch         = "main"
  compose_path   = %q
  resource_id    = %q
  project_id     = lyngbak_project.t.id
  label          = %q
%s
}
`, name, compose, acctest.ResourceID(), label, extra)
}

func checkStackDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_stack" && rs.Type != "miget_stack" {
			continue
		}
		if _, err := c.Stacks.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("stack %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return checkProjectDestroyed(s)
}

func TestAccStack_basic(t *testing.T) {
	addr := "lyngbak_stack.t"
	name := acctest.RandomName()
	overrides := "  env_var_overrides = { mailpit = { MP_UI_AUTH = \"admin:tfacc-secret\" } }\n"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkStackDestroyed,
		Steps: []resource.TestStep{
			{
				Config: stackAccConfig(name, name, "mailpit", overrides),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "label", name),
					resource.TestCheckResourceAttr(addr, "repository_url", "https://github.com/deployable-sh/stacks"),
					resource.TestCheckResourceAttr(addr, "branch", "main"),
					resource.TestCheckResourceAttr(addr, "compose_path", "mailpit"),
					resource.TestCheckResourceAttr(addr, "resource_id", acctest.ResourceID()),
					resource.TestCheckResourceAttrSet(addr, "name"),
					resource.TestCheckResourceAttrSet(addr, "state"),
					resource.TestCheckResourceAttrPair(addr, "project_id", "lyngbak_project.t", "id"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts", "env_var_overrides", "repository_url"},
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if got := states[0].Attributes["repository_url"]; got != "https://github.com/deployable-sh/stacks.git" {
						return fmt.Errorf("imported repository_url = %q", got)
					}
					return nil
				},
			},
			{
				Config: stackAccConfig(name, name+"-renamed", "mailpit", overrides),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "label", name+"-renamed"),
			},
			{
				Config:           stackAccConfig(name, name+"-renamed", "mailpit", overrides),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
		},
	})
}

func TestAccStack_moveFromTwin(t *testing.T) {
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkStackDestroyed,
		Steps: acctest.MoveSteps(stackAccConfig(name, name, "memos", ""), "lyngbak_stack.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "compose_path", "memos")
		}),
	})
}
