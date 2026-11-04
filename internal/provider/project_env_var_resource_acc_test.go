package provider_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func projectEnvVarConfig(project, key, value string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}
`, project) + projectEnvVarResource("lyngbak_project.p.id", key, value)
}

func projectEnvVarResource(projectRef, key, value string) string {
	return fmt.Sprintf(`
resource "lyngbak_project_env_var" "t" {
  project_id = %s
  key        = %q
  value      = %q
}
`, projectRef, key, value)
}

func importSecretFileByFilename(addr, parentAttr string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return "", fmt.Errorf("%s not found in state", addr)
		}
		return rs.Primary.Attributes[parentAttr] + "/" + rs.Primary.Attributes["filename"], nil
	}
}

func importProjectChildID(addr string) resource.ImportStateIdFunc {
	return func(s *terraform.State) (string, error) {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return "", fmt.Errorf("%s not found in state", addr)
		}
		return rs.Primary.ID, nil
	}
}

func TestAccProjectEnvVar_basic(t *testing.T) {
	addr := "lyngbak_project_env_var.t"
	project := acctest.RandomName()
	var projectID string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed,
		Steps: []resource.TestStep{
			{
				Config: projectEnvVarConfig(project, "TFACC_KEY", "one"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "value")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "value", "one"),
					resource.TestCheckResourceAttrWith(addr, "project_id", func(v string) error {
						projectID = v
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
				Config: projectEnvVarConfig(project, "TFACC_KEY", "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "value", "two"),
			},
			{
				PreConfig: func() {
					if err := acctest.Client(t).ProjectVars.Update(context.Background(), projectID, "TFACC_KEY", "drifted"); err != nil {
						t.Fatal(err)
					}
				},
				Config: projectEnvVarConfig(project, "TFACC_KEY", "two"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "value", "two"),
			},
		},
	})
}

func TestAccProjectEnvVar_moveFromTwin(t *testing.T) {
	cfg := projectEnvVarConfig(acctest.RandomName(), "TFACC_KEY", "moved")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkProjectDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_project_env_var.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "value", "moved")
		}),
	})
}
