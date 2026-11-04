package provider_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func projectResourceAssignmentConfig(project string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}
`, project) + projectResourceAssignmentResource("lyngbak_project.p.id")
}

func projectOnlyConfig(project string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}
`, project)
}

func projectResourceAssignmentResource(projectRef string) string {
	return fmt.Sprintf(`
resource "lyngbak_project_resource_assignment" "t" {
  project_id  = %s
  resource_id = %q
}
`, projectRef, acctest.ResourceID())
}

func projectListsFixture(projectID string) (bool, error) {
	p, err := acctest.EnvClient().Projects.Get(context.Background(), projectID)
	if err != nil {
		return false, err
	}
	for _, r := range p.Resources {
		if r.UUID == acctest.ResourceID() {
			return true, nil
		}
	}
	return false, nil
}

func checkProjectNotListingFixture(addr string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[addr]
		if !ok {
			return fmt.Errorf("%s not found in state", addr)
		}
		listed, err := projectListsFixture(rs.Primary.ID)
		if err != nil {
			return err
		}
		if listed {
			return fmt.Errorf("project %s still lists the resource", rs.Primary.ID)
		}
		return nil
	}
}

func TestAccProjectResourceAssignment_basic(t *testing.T) {
	addr := "lyngbak_project_resource_assignment.t"
	project := acctest.RandomName()
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed,
		Steps: []resource.TestStep{
			{
				Config: projectResourceAssignmentConfig(project),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "resource_id", acctest.ResourceID()),
					resource.TestCheckResourceAttr(addr, "with_hosting_projects", "false"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importProjectChildID(addr),
			},
			{
				Config: projectOnlyConfig(project),
				Check:  checkProjectNotListingFixture("lyngbak_project.p"),
			},
		},
	})
}

func TestAccProjectResourceAssignment_moveFromTwin(t *testing.T) {
	cfg := projectResourceAssignmentConfig(acctest.RandomName())
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkProjectDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_project_resource_assignment.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "resource_id", acctest.ResourceID())
		}),
	})
}
