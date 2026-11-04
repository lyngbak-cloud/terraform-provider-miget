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

func bucketConfig(label, visibility string, withPolicy bool) string {
	return bucketConfigDisk(label, visibility, withPolicy, "")
}

func bucketConfigDisk(label, visibility string, withPolicy bool, disk string) string {
	extra := ""
	if disk != "" {
		extra += "  disk_size   = " + disk + "\n"
	}
	if visibility != "" {
		extra += fmt.Sprintf("  visibility  = %q\n", visibility)
	}
	if withPolicy {
		extra += `  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [{
      Effect    = "Allow"
      Principal = "*"
      Action    = ["s3:GetObject"]
      Resource  = ["arn:aws:s3:::*/*"]
    }]
  })
`
	}
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_bucket" "t" {
  label       = %q
  resource_id = %q
%s}
`, label, acctest.ResourceID(), extra)
}

func checkBucketDestroyed(s *terraform.State) error {
	c := acctest.EnvClient()
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "lyngbak_bucket" && rs.Type != "miget_bucket" {
			continue
		}
		if _, err := c.Buckets.Get(context.Background(), rs.Primary.ID); !lyngbak.IsNotFound(err) {
			return fmt.Errorf("bucket %s still exists: %v", rs.Primary.ID, err)
		}
	}
	return nil
}

func TestAccBucket_basic(t *testing.T) {
	addr := "lyngbak_bucket.t"
	label := acctest.RandomName()
	var id string
	captureID := resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
		id = v
		return nil
	})
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkBucketDestroyed,
		Steps: []resource.TestStep{
			{
				Config: bucketConfig(label, "", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{acctest.ExpectSensitive(addr, "s3_secret_key")},
				},
				Check: resource.ComposeTestCheckFunc(
					captureID,
					resource.TestCheckResourceAttr(addr, "state", "active"),
					resource.TestCheckResourceAttr(addr, "visibility", "private_access"),
					resource.TestCheckResourceAttr(addr, "disk_size", "0.1"),
					resource.TestCheckResourceAttrSet(addr, "s3_access_key"),
					resource.TestCheckResourceAttrSet(addr, "s3_secret_key"),
					resource.TestCheckNoResourceAttr(addr, "policy"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config:           bucketConfig(label, "", true),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckResourceAttrSet(addr, "policy"),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config:           bucketConfig(label, "public_access", true),
				ConfigPlanChecks: update,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "visibility", "public_access"),
					resource.TestCheckResourceAttrSet(addr, "public_endpoint"),
				),
			},
			{
				Config:           bucketConfig(label, "public_access", false),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckNoResourceAttr(addr, "policy"),
			},
			{
				PreConfig: func() {
					_, err := acctest.Client(t).Buckets.Update(context.Background(), id, &lyngbak.UpdateBucketRequest{Label: label + "-x"})
					if err != nil {
						t.Fatal(err)
					}
				},
				Config:           bucketConfig(label, "public_access", false),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckResourceAttr(addr, "label", label),
			},
			{
				Config:           bucketConfigDisk(label, "public_access", false, "0.2"),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckResourceAttr(addr, "disk_size", "0.2"),
			},
		},
	})
}

func TestAccBucket_moveFromTwin(t *testing.T) {
	cfg := bucketConfig(acctest.RandomName(), "", false)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_8_0)},
		CheckDestroy:             checkBucketDestroyed,
		Steps: acctest.MoveSteps(cfg, "lyngbak_bucket.t", func(addr string) resource.TestCheckFunc {
			return resource.TestCheckResourceAttr(addr, "state", "active")
		}),
	})
}

func bucketACLProjectConfig(label, acl, project string) string {
	extra := ""
	if acl != "" {
		extra += fmt.Sprintf("  acl         = %q\n", acl)
	}
	if project != "" {
		extra += fmt.Sprintf("  project_id  = %s\n", project)
	}
	return fmt.Sprintf(`
provider "lyngbak" {}

resource "lyngbak_project" "p1" {
  name = "%[1]s-1"
}

resource "lyngbak_project" "p2" {
  name = "%[1]s-2"
}

resource "lyngbak_bucket" "t" {
  label       = %[1]q
  resource_id = %[2]q
  depends_on  = [lyngbak_project.p1, lyngbak_project.p2]
%[3]s}
`, label, acctest.ResourceID(), extra)
}

func TestAccBucket_aclAndProject(t *testing.T) {
	addr := "lyngbak_bucket.t"
	label := acctest.RandomName()
	aclA := `<AccessControlPolicy><Owner><ID>owner</ID></Owner><AccessControlList></AccessControlList></AccessControlPolicy>`
	aclB := `<AccessControlPolicy><Owner><ID>owner2</ID></Owner><AccessControlList></AccessControlList></AccessControlPolicy>`
	update := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy: func(s *terraform.State) error {
			if err := checkBucketDestroyed(s); err != nil {
				return err
			}
			return checkProjectDestroyed(s)
		},
		Steps: []resource.TestStep{
			{
				Config: bucketACLProjectConfig(label, "", ""),
				Check:  resource.TestCheckNoResourceAttr(addr, "acl"),
			},
			{
				Config:           bucketACLProjectConfig(label, aclA, ""),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckResourceAttr(addr, "acl", aclA),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{
				Config:           bucketACLProjectConfig(label, aclB, ""),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckResourceAttr(addr, "acl", aclB),
			},
			{
				Config:           bucketACLProjectConfig(label, "", ""),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckNoResourceAttr(addr, "acl"),
			},
			{
				Config:           bucketACLProjectConfig(label, "", "lyngbak_project.p1.id"),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckResourceAttrPair(addr, "project_id", "lyngbak_project.p1", "id"),
			},
			{
				Config:           bucketACLProjectConfig(label, "", "lyngbak_project.p2.id"),
				ConfigPlanChecks: update,
				Check:            resource.TestCheckResourceAttrPair(addr, "project_id", "lyngbak_project.p2", "id"),
			},
			{
				Config: bucketACLProjectConfig(label, "", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: resource.TestCheckResourceAttrPair(addr, "project_id", "lyngbak_project.p2", "id"),
			},
		},
	})
}
