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

func accPlan() string {
	if v := os.Getenv("MIGET_ACC_FREE_PLAN"); v != "" {
		return v
	}
	return "hobby-1c-1g"
}

func resourceConfig(labels string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_resource" "t" {
  plan_code_name = %q
  region_code    = "eu-east-1"
  labels         = %s
}
`, accPlan(), labels)
}

func checkResourceDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_resource" && rs.Type != "miget_resource" {
			continue
		}
		if _, err := c.Resources.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("resource %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return nil
}

func TestAccResource_basic(t *testing.T) {
	addr := "lyngbak_resource.t"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkResourceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: resourceConfig(`["tfacc"]`),
				Check:  resource.TestCheckResourceAttr(addr, "state", "active"),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config: resourceConfig(`["tfacc", "two"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "labels.#", "2"),
			},
			{
				PreConfig: func() {
					c := acctest.Client(t)
					rs, err := c.Resources.List(context.Background())
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range rs {
						if len(r.Labels) == 2 && contains(r.Labels, "tfacc") && contains(r.Labels, "two") {
							if _, err := c.Resources.UpdateLabels(context.Background(), r.UUID, []string{"tfacc"}); err != nil {
								t.Fatal(err)
							}
							return
						}
					}
					t.Fatal("drift target not found")
				},
				Config: resourceConfig(`["tfacc", "two"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "labels.#", "2"),
			},
		},
	})
}

func contains(l []string, v string) bool {
	for _, s := range l {
		if s == v {
			return true
		}
	}
	return false
}

func TestAccResource_moveFromTwin(t *testing.T) {
	cfg := resourceConfig(`["tfacc"]`)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkResourceDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_resource.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "state", "active")
		}),
	})
}

func TestAccResourceDataSource(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "lyngbak" {}

data "lyngbak_resource" "t" {
  id = %q
}
`, acctest.ResourceID()),
			Check: resource.TestCheckResourceAttr("data.lyngbak_resource.t", "state", "active"),
		}},
	})
}

func TestAccResource_importOmittedAttributes(t *testing.T) {
	body := fmt.Sprintf(`
  plan_code_name = %q
  region_code    = "eu-east-1"
`, accPlan())
	created := "provider \"lyngbak\" {}\n\nresource \"lyngbak_resource\" \"t\" {" + body + "}\n"
	forgotten := "provider \"lyngbak\" {}\n\nremoved {\n  from = lyngbak_resource.t\n  lifecycle {\n    destroy = false\n  }\n}\n"
	imported := "provider \"lyngbak\" {}\n\nresource \"lyngbak_resource\" \"u\" {" + body + "}\n"
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_7_0)},
		CheckDestroy:             checkResourceDestroyed,
		Steps: []resource.TestStep{
			{
				Config: created,
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources["lyngbak_resource.t"].Primary.ID
					return nil
				},
			},
			{Config: forgotten},
			{
				Config:             imported,
				ResourceName:       "lyngbak_resource.u",
				ImportState:        true,
				ImportStatePersist: true,
				ImportStateIdFunc:  func(*terraform.State) (string, error) { return id, nil },
			},
			{
				Config: imported,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
		},
	})
}
