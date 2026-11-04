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

func projectConfig(name, description string) string {
	if description == "" {
		return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "t" {
  name = %q
}
`, name)
	}
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "t" {
  name        = %q
  description = %q
}
`, name, description)
}

func checkProjectDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_project" && rs.Type != "miget_project" {
			continue
		}
		if _, err := c.Projects.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("project %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return nil
}

func TestAccProject_basic(t *testing.T) {
	addr := "lyngbak_project.t"
	name := acctest.RandomName()
	renamed := acctest.RandomName()
	var id string
	captureID := resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
		id = v
		return nil
	})
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed,
		Steps: []resource.TestStep{
			{
				Config: projectConfig(name, "first"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", name),
					resource.TestCheckResourceAttr(addr, "description", "first"),
					captureID,
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: projectConfig(renamed, "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", renamed),
					resource.TestCheckResourceAttr(addr, "description", "second"),
				),
			},
			{
				Config: projectConfig(renamed, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "description", ""),
			},
			{
				PreConfig: func() {
					_, err := acctest.Client(t).Projects.Update(context.Background(), id, &lyngbak.UpdateProjectRequest{Name: name})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: projectConfig(renamed, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(addr, "name", renamed),
			},
		},
	})
}

func TestAccProject_disappears(t *testing.T) {
	addr := "lyngbak_project.t"
	cfg := projectConfig(acctest.RandomName(), "")
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
					id = v
					return nil
				}),
			},
			{
				PreConfig: func() {
					if err := acctest.Client(t).Projects.Delete(context.Background(), id); err != nil {
						t.Fatal(err)
					}
				},
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
			},
		},
	})
}

func TestAccProject_moveFromTwin(t *testing.T) {
	cfg := projectConfig(acctest.RandomName(), "moved")
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkProjectDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_project.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "description", "moved")
		}),
	})
}

func TestAccProjectDataSource(t *testing.T) {
	name := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed,
		Steps: []resource.TestStep{{
			Config: projectConfig(name, "ds") + `
data "lyngbak_project" "t" {
  name = lyngbak_project.t.name
}
`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttrPair("data.lyngbak_project.t", "id", "lyngbak_project.t", "id"),
				resource.TestCheckResourceAttr("data.lyngbak_project.t", "description", "ds"),
			),
		}},
	})
}

func projectEnvConfig(name, env string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "t" {
  name = %q
  env  = %s
}
`, name, env)
}

func checkProjectVars(id *string, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		vars, err := acctest.EnvClient().ProjectVars.List(context.Background(), *id)
		if err != nil {
			return err
		}
		got := map[string]string{}
		for _, v := range vars {
			got[v.Key] = v.Value
		}
		if len(got) != len(want) {
			return fmt.Errorf("expected project variables %v, got %v", want, got)
		}
		for k, val := range want {
			if got[k] != val {
				return fmt.Errorf("expected project variables %v, got %v", want, got)
			}
		}
		return nil
	}
}

func TestAccProject_inlineEnv(t *testing.T) {
	addr := "lyngbak_project.t"
	name := acctest.RandomName()
	var id string
	updated := projectEnvConfig(name, `{ A = "2", B = "3" }`)
	updateOnly := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed,
		Steps: []resource.TestStep{
			{
				Config: projectEnvConfig(name, `{ A = "1" }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "env")},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
						id = v
						return nil
					}),
					resource.TestCheckResourceAttr(addr, "env.A", "1"),
					checkProjectVars(&id, map[string]string{"A": "1"}),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config:           updated,
				ConfigPlanChecks: updateOnly,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "env.%", "2"),
					checkProjectVars(&id, map[string]string{"A": "2", "B": "3"}),
				),
			},
			{
				PreConfig: func() {
					if err := acctest.Client(t).ProjectVars.Delete(context.Background(), id, "B"); err != nil {
						t.Fatal(err)
					}
				},
				Config:           updated,
				ConfigPlanChecks: updateOnly,
				Check:            checkProjectVars(&id, map[string]string{"A": "2", "B": "3"}),
			},
		},
	})
}
