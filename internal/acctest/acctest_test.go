package acctest

import (
	"context"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func planWith(after any) *tfjson.Plan {
	return &tfjson.Plan{ResourceChanges: []*tfjson.ResourceChange{{
		Address: "lyngbak_x.a",
		Change:  &tfjson.Change{AfterSensitive: after},
	}}}
}

func runCheck(plan *tfjson.Plan, path ...string) error {
	var resp plancheck.CheckPlanResponse
	ExpectSensitive("lyngbak_x.a", path...).CheckPlan(context.Background(), plancheck.CheckPlanRequest{Plan: plan}, &resp)
	return resp.Error
}

func TestExpectSensitive(t *testing.T) {
	after := map[string]any{
		"token":      true,
		"basic_auth": map[string]any{"user": false, "password": true},
		"env":        true,
		"list":       []any{map[string]any{"v": true}},
		"plain":      false,
	}
	plan := planWith(after)
	for _, p := range [][]string{{"token"}, {"basic_auth", "password"}, {"env"}, {"env", "KEY"}, {"list", "0", "v"}} {
		if err := runCheck(plan, p...); err != nil {
			t.Fatalf("%v: %v", p, err)
		}
	}
	for _, p := range [][]string{{"plain"}, {"basic_auth", "user"}, {"missing"}, {"basic_auth"}, {"list", "1", "v"}} {
		if runCheck(plan, p...) == nil {
			t.Fatalf("%v: expected error", p)
		}
	}
	var resp plancheck.CheckPlanResponse
	ExpectSensitive("other.addr", "token").CheckPlan(context.Background(), plancheck.CheckPlanRequest{Plan: plan}, &resp)
	if resp.Error == nil {
		t.Fatal("expected error for unknown address")
	}
}

func TestCheckDevTarget(t *testing.T) {
	set := func(skip string) {
		env := map[string]string{
			"MIGET_API_TOKEN":       "t",
			"MIGET_WORKSPACE_ID":    "w",
			"MIGET_API_URL":         "https://example.test/api/v1",
			"MIGET_ACC_RESOURCE_ID": "r",
		}
		for k, v := range env {
			if k == skip {
				v = ""
			}
			t.Setenv(k, v)
		}
	}
	set("")
	if err := CheckDevTarget(); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"MIGET_API_TOKEN", "MIGET_WORKSPACE_ID", "MIGET_API_URL", "MIGET_ACC_RESOURCE_ID"} {
		set(k)
		if CheckDevTarget() == nil {
			t.Fatalf("missing %s accepted", k)
		}
	}
	for _, u := range []string{"https://app.miget.com/api/v1", "https://APP.MIGET.COM/api/v1", "https://app.miget.com./api/v1"} {
		set("")
		t.Setenv("MIGET_API_URL", u)
		if CheckDevTarget() == nil {
			t.Fatalf("%s accepted", u)
		}
	}
}

func TestMovedBlocks(t *testing.T) {
	cfg := `
provider "lyngbak" {}

resource "lyngbak_project" "p" {
  name = "x"
}

resource "lyngbak_project_env_var" "t" {
  project_id = lyngbak_project.p.id
}
`
	moved, checks := movedBlocks(cfg)
	if len(checks) != 2 {
		t.Fatalf("got %d checks, want 2", len(checks))
	}
	for _, want := range []string{
		"from = miget_project.p\n  to   = lyngbak_project.p",
		"from = miget_project_env_var.t\n  to   = lyngbak_project_env_var.t",
	} {
		if !strings.Contains(moved, want) {
			t.Fatalf("missing %q in %s", want, moved)
		}
	}
	if strings.Count(moved, "moved {") != 2 {
		t.Fatalf("want 2 moved blocks: %s", moved)
	}
}
