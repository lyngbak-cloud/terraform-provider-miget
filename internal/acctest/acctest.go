package acctest

import (
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/lyngbak-cloud/lyngbak-go"
	"github.com/lyngbak-cloud/terraform-provider-lyngbak/internal/provider"
)

var ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"lyngbak": providerserver.NewProtocol6WithError(provider.New("test", "lyngbak")()),
	"miget":   providerserver.NewProtocol6WithError(provider.New("test", "miget")()),
}

func CheckDevTarget() error {
	for _, k := range []string{"MIGET_API_TOKEN", "MIGET_WORKSPACE_ID", "MIGET_API_URL", "MIGET_ACC_RESOURCE_ID"} {
		if os.Getenv(k) == "" {
			return fmt.Errorf("%s must be set for acceptance tests", k)
		}
	}
	u, err := url.Parse(os.Getenv("MIGET_API_URL"))
	if err != nil {
		return fmt.Errorf("invalid MIGET_API_URL: %w", err)
	}
	if strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "app.miget.com") {
		return fmt.Errorf("acceptance tests must not run against the production API")
	}
	return nil
}

func PreCheck(t *testing.T) {
	t.Helper()
	if err := CheckDevTarget(); err != nil {
		t.Fatal(err)
	}
}

func RandomName() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 6)
	for i := range b {
		b[i] = chars[rand.Intn(len(chars))]
	}
	return "tfacc-" + string(b)
}

func ResourceID() string {
	return os.Getenv("MIGET_ACC_RESOURCE_ID")
}

func EnvClient() *lyngbak.Client {
	return lyngbak.New(os.Getenv("MIGET_API_TOKEN"),
		lyngbak.WithBaseURL(os.Getenv("MIGET_API_URL")),
		lyngbak.WithWorkspaceID(os.Getenv("MIGET_WORKSPACE_ID")),
		lyngbak.WithHTTPClient(&http.Client{}),
	)
}

func Client(t *testing.T) *lyngbak.Client {
	t.Helper()
	PreCheck(t)
	return EnvClient()
}

func Twin(cfg string) string {
	cfg = strings.ReplaceAll(cfg, `provider "lyngbak"`, `provider "miget"`)
	return strings.ReplaceAll(cfg, "lyngbak_", "miget_")
}

var resourceBlock = regexp.MustCompile(`(?m)^resource\s+"lyngbak_([a-z0-9_]+)"\s+"([^"]+)"`)

func movedBlocks(cfg string) (string, []plancheck.PlanCheck) {
	var blocks strings.Builder
	var checks []plancheck.PlanCheck
	for _, m := range resourceBlock.FindAllStringSubmatch(cfg, -1) {
		to := "lyngbak_" + m[1] + "." + m[2]
		from := "miget_" + m[1] + "." + m[2]
		blocks.WriteString("\nmoved {\n  from = " + from + "\n  to   = " + to + "\n}\n")
		checks = append(checks, plancheck.ExpectResourceAction(to, plancheck.ResourceActionNoop))
	}
	return blocks.String(), checks
}

func MoveSteps(cfg, addr string, check func(addr string) resource.TestCheckFunc) []resource.TestStep {
	twin := strings.Replace(addr, "lyngbak_", "miget_", 1)
	moved, noops := movedBlocks(cfg)
	return []resource.TestStep{
		{Config: Twin(cfg), Check: check(twin)},
		{
			Config:           cfg + moved,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: noops},
			Check:            check(addr),
		},
		{
			Config: cfg,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	}
}

type expectSensitive struct {
	addr string
	path []string
}

func ExpectSensitive(addr string, attr ...string) plancheck.PlanCheck {
	return expectSensitive{addr: addr, path: attr}
}

func isMarked(node any, path []string) bool {
	if b, ok := node.(bool); ok {
		return b
	}
	if len(path) == 0 {
		return false
	}
	switch n := node.(type) {
	case map[string]any:
		next, ok := n[path[0]]
		return ok && isMarked(next, path[1:])
	case []any:
		i, err := strconv.Atoi(path[0])
		if err != nil || i < 0 || i >= len(n) {
			return false
		}
		return isMarked(n[i], path[1:])
	}
	return false
}

func (e expectSensitive) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != e.addr || rc.Change == nil {
			continue
		}
		if !isMarked(rc.Change.AfterSensitive, e.path) {
			resp.Error = fmt.Errorf("%s: attribute %q is not marked sensitive in the plan", e.addr, strings.Join(e.path, "."))
		}
		return
	}
	resp.Error = fmt.Errorf("resource %s not found in plan", e.addr)
}
