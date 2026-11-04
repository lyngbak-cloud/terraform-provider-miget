package provider_test

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/acctest"
)

type appInlineValues struct {
	env     string
	public  bool
	domains []string
	command string
}

func appInlineConfig(c appAccConfig, v appInlineValues) string {
	quoted := make([]string, len(v.domains))
	for i, d := range v.domains {
		quoted[i] = fmt.Sprintf("%q", d)
	}
	c.extra = fmt.Sprintf(`  env          = %s
  secret_files = { "/app/s.txt" = "one" }
  ports        = [{ internal_port = 8080, protocol = "tcp", public = %t }]
  domains      = [%s]
  cronjobs = {
    tick = { command = %q, schedule = "*/30 * * * *" }
  }
`, v.env, v.public, strings.Join(quoted, ", "), v.command)
	return c.String()
}

func checkAppVars(id *string, want map[string]string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		vars, err := acctest.EnvClient().Vars.List(context.Background(), *id)
		if err != nil {
			return err
		}
		got := map[string]string{}
		for _, v := range vars {
			got[v.Key] = v.Value
		}
		for k, val := range want {
			if got[k] != val {
				return fmt.Errorf("app variable %s: expected %q, got %q (all: %v)", k, val, got[k], got)
			}
		}
		return nil
	}
}

func withApex(v appInlineValues, names ...string) appInlineValues {
	v.domains = append(append([]string{}, v.domains...), names...)
	return v
}

func checkAppSecretFiles(id *string, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		files, err := acctest.EnvClient().SecretFiles.List(context.Background(), *id)
		if err != nil {
			return err
		}
		var got []string
		for _, f := range files {
			got = append(got, f.Filename)
		}
		sort.Strings(got)
		if strings.Join(got, ",") != want {
			return fmt.Errorf("expected secret files %s, got %v", want, got)
		}
		return nil
	}
}

func checkAppPorts(id *string, want string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		ports, err := acctest.EnvClient().Ports.List(context.Background(), *id)
		if err != nil {
			return err
		}
		var got []string
		for _, p := range ports {
			got = append(got, fmt.Sprintf("%d/%s/%t", p.InternalPort, p.Protocol, p.Public))
		}
		sort.Strings(got)
		if strings.Join(got, ",") != want {
			return fmt.Errorf("expected ports %s, got %v", want, got)
		}
		return nil
	}
}

func TestAccApp_inline(t *testing.T) {
	addr := "lyngbak_app.t"
	cfg := newAppAccConfig()
	d1 := acctest.RandomName() + ".tfacc.example.com"
	d2 := acctest.RandomName() + ".tfacc.example.com"
	apex := acctest.RandomName() + ".example"
	first := appInlineValues{env: `{ A = "1" }`, domains: []string{d1}, command: "echo hi"}
	second := appInlineValues{env: `{ A = "2", B = "3" }`, public: true, domains: []string{d1, d2}, command: "echo bye"}
	var id string
	updateOnly := resource.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
	}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: appInlineConfig(cfg, first),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						acctest.ExpectSensitive(addr, "env"),
						acctest.ExpectSensitive(addr, "secret_files"),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
						id = v
						return nil
					}),
					resource.TestCheckResourceAttr(addr, "env.%", "1"),
					resource.TestCheckResourceAttr(addr, "env.A", "1"),
					resource.TestCheckResourceAttr(addr, "secret_files./app/s.txt", "one"),
					resource.TestCheckResourceAttrSet(addr, "secret_file_names./app/s.txt"),
					resource.TestCheckResourceAttr(addr, "ports.#", "1"),
					resource.TestCheckTypeSetElemNestedAttrs(addr, "ports.*", map[string]string{"internal_port": "8080", "protocol": "tcp", "public": "false"}),
					resource.TestCheckResourceAttrSet(addr, "port_ids.8080/tcp"),
					resource.TestCheckResourceAttr(addr, "domains.#", "1"),
					resource.TestCheckTypeSetElemAttr(addr, "domains.*", d1),
					resource.TestCheckResourceAttr(addr, "domain_ids.%", "1"),
					resource.TestCheckResourceAttr(addr, "domain_details.%", "1"),
					resource.TestCheckResourceAttrSet(addr, "domain_details."+d1+".id"),
					resource.TestCheckResourceAttr(addr, "cronjobs.tick.command", "echo hi"),
					resource.TestCheckResourceAttr(addr, "cronjobs.tick.schedule", "*/30 * * * *"),
					resource.TestCheckResourceAttrSet(addr, "cronjob_ids.tick"),
					checkAppPorts(&id, "5000/tcp/false,8080/tcp/false"),
				),
			},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"secret_files", "secret_file_names", "wait_for_running", "timeouts"},
			},
			{
				Config:           appInlineConfig(cfg, second),
				ConfigPlanChecks: updateOnly,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "env.%", "2"),
					resource.TestCheckResourceAttr(addr, "env.A", "2"),
					resource.TestCheckResourceAttr(addr, "env.B", "3"),
					resource.TestCheckTypeSetElemNestedAttrs(addr, "ports.*", map[string]string{"internal_port": "8080", "protocol": "tcp", "public": "true"}),
					resource.TestCheckResourceAttr(addr, "domains.#", "2"),
					resource.TestCheckTypeSetElemAttr(addr, "domains.*", d2),
					resource.TestCheckResourceAttr(addr, "domain_ids.%", "2"),
					resource.TestCheckResourceAttr(addr, "domain_details.%", "2"),
					resource.TestCheckResourceAttrSet(addr, "domain_details."+d1+".id"),
					resource.TestCheckResourceAttrSet(addr, "domain_details."+d2+".id"),
					resource.TestCheckResourceAttr(addr, "cronjobs.tick.command", "echo bye"),
					checkAppVars(&id, map[string]string{"A": "2", "B": "3"}),
					checkAppPorts(&id, "5000/tcp/false,8080/tcp/true"),
				),
			},
			{
				PreConfig: func() {
					c := acctest.Client(t)
					if err := c.Vars.Delete(context.Background(), id, "B"); err != nil {
						t.Fatal(err)
					}
					if _, err := c.SecretFiles.Create(context.Background(), id, &lyngbak.SecretFileRequest{Filename: "/app/extra.txt", Text: "x"}); err != nil {
						t.Fatal(err)
					}
				},
				Config:           appInlineConfig(cfg, second),
				ConfigPlanChecks: updateOnly,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "env.B", "3"),
					resource.TestCheckResourceAttr(addr, "secret_files.%", "1"),
					checkAppVars(&id, map[string]string{"A": "2", "B": "3"}),
					checkAppSecretFiles(&id, "/app/s.txt"),
				),
			},
			{
				Config:      appInlineConfig(cfg, withApex(second, apex)),
				ExpectError: regexp.MustCompile(`Add www\.` + regexp.QuoteMeta(apex) + ` to domains`),
			},
			{
				Config:           appInlineConfig(cfg, withApex(second, apex, "www."+apex)),
				ConfigPlanChecks: updateOnly,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "domains.#", "4"),
					resource.TestCheckTypeSetElemAttr(addr, "domains.*", apex),
					resource.TestCheckTypeSetElemAttr(addr, "domains.*", "www."+apex),
					resource.TestCheckResourceAttr(addr, "domain_ids.%", "4"),
					resource.TestCheckResourceAttr(addr, "domain_details.%", "4"),
					resource.TestCheckResourceAttrSet(addr, "domain_details."+apex+".id"),
					resource.TestCheckResourceAttrSet(addr, "domain_details.www."+apex+".id"),
				),
			},
		},
	})
}

func TestAccApp_inlineEnvReleased(t *testing.T) {
	addr := "lyngbak_app.t"
	cfg := newAppAccConfig()
	var id string
	withEnv := cfg
	withEnv.extra = "  env = { KEEP = \"1\" }\n"
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkAppDestroyed,
		Steps: []resource.TestStep{
			{
				Config: withEnv.String(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrWith(addr, "id", func(v string) error {
						id = v
						return nil
					}),
					resource.TestCheckResourceAttr(addr, "env.KEEP", "1"),
				),
			},
			{
				Config: cfg.String(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "env.%"),
					checkAppVars(&id, map[string]string{"KEEP": "1"}),
				),
			},
		},
	})
}
