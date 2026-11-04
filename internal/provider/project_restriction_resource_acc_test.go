package provider_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

func restrictionAccConfig(name, subject string) string {
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = %q
}

resource "lyngbak_project_restriction" "t" {
  project_id = lyngbak_project.p.id
%s
}
`, name, subject)
}

func checkRestrictionDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_project_restriction" && rs.Type != "miget_project_restriction" {
			continue
		}
		project, rawID, _ := strings.Cut(rs.Primary.ID, "/")
		id, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil {
			return err
		}
		got, err := c.Projects.Get(context.Background(), project)
		if lyngbak.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range got.Restrictions {
			if entry.ID == id {
				return fmt.Errorf("restriction %s still exists", rs.Primary.ID)
			}
		}
	}
	return checkProjectDestroyed(s)
}

func restrictionSteps(name, key, value string, ignore []string) []resource.TestStep {
	addr := "lyngbak_project_restriction.t"
	subject := fmt.Sprintf("  %s = %q\n", key, value)
	return []resource.TestStep{
		{
			Config: restrictionAccConfig(name, subject),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(addr, key, value),
				resource.TestCheckResourceAttrSet(addr, "id"),
			),
		},
		{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: ignore},
		{
			Config:           restrictionAccConfig(name, subject),
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		},
	}
}

func TestAccProjectRestriction_user(t *testing.T) {
	email := os.Getenv("MIGET_ACC_RESTRICTION_USER_EMAIL")
	if email == "" {
		t.Skip("set MIGET_ACC_RESTRICTION_USER_EMAIL to a member of an organization or enterprise dev workspace")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkRestrictionDestroyed,
		Steps:                    restrictionSteps(acctest.RandomName(), "user_email", email, []string{"user_email"}),
	})
}

func TestAccProjectRestriction_role(t *testing.T) {
	role := os.Getenv("MIGET_ACC_RESTRICTION_ROLE_NAME")
	if role == "" {
		t.Skip("set MIGET_ACC_RESTRICTION_ROLE_NAME to a role of an organization or enterprise dev workspace")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkRestrictionDestroyed,
		Steps:                    restrictionSteps(acctest.RandomName(), "role_name", role, nil),
	})
}

func TestAccProjectRestriction_moveFromTwin(t *testing.T) {
	role := os.Getenv("MIGET_ACC_RESTRICTION_ROLE_NAME")
	if role == "" {
		t.Skip("set MIGET_ACC_RESTRICTION_ROLE_NAME to a role of an organization or enterprise dev workspace")
	}
	cfg := restrictionAccConfig(acctest.RandomName(), fmt.Sprintf("  role_name = %q\n", role))
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkRestrictionDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_project_restriction.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "role_name", role)
		}),
	})
}
