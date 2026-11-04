package provider_test

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

const regionsConfig = `
provider "lyngbak" {}

data "lyngbak_regions" "all" {}
`

func TestAccRegions(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: regionsConfig,
			Check:  resource.TestCheckTypeSetElemNestedAttrs("data.lyngbak_regions.all", "regions.*", map[string]string{"code": "eu-east-1"}),
		}},
	})
}

func TestAccRegions_miget(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: acctest.Twin(regionsConfig),
			Check:  resource.TestCheckTypeSetElemNestedAttrs("data.miget_regions.all", "regions.*", map[string]string{"code": "eu-east-1"}),
		}},
	})
}

func TestAccPlans(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
provider "lyngbak" {}

data "lyngbak_plans" "all" {}
`,
			Check: resource.TestCheckTypeSetElemNestedAttrs("data.lyngbak_plans.all", "plans.*", map[string]string{
				"code_name": "miget_hobby_0",
				"cpu_size":  "0.1",
			}),
		}},
	})
}

func TestAccComponents(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
provider "lyngbak" {}

data "lyngbak_components" "all" {}
`,
			Check: resource.TestCheckTypeSetElemNestedAttrs("data.lyngbak_components.all", "components.*", map[string]string{"code_name": "dev_ram"}),
		}},
	})
}

func TestAccGitCredentials(t *testing.T) {
	if os.Getenv("MIGET_ACC_GIT_CREDENTIALS") != "1" {
		t.Skip("dev token lacks git credential scope")
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{{
			Config: `
provider "lyngbak" {}

data "lyngbak_git_credentials" "all" {}
`,
			Check: resource.TestCheckResourceAttrSet("data.lyngbak_git_credentials.all", "id"),
		}},
	})
}
