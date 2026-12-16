package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestAppChildSchemas(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name    string
		schema  schema.Schema
		sens    string
		replace []string
		inline  string
		res     resource.ResourceWithImportState
	}{
		{"env_var", appEnvVarSchema(), "value", []string{"app_id", "key"}, "env", newAppEnvVarResource("lyngbak").(resource.ResourceWithImportState)},
		{"secret_file", appSecretFileSchema(), "text", []string{"app_id", "filename"}, "secret_files", newAppSecretFileResource("lyngbak").(resource.ResourceWithImportState)},
		{"domain", appDomainSchema(), "", []string{"app_id", "name"}, "domains", newAppDomainResource("lyngbak").(resource.ResourceWithImportState)},
		{"port", appPortSchema(), "", []string{"app_id", "internal_port", "protocol"}, "ports", newAppPortResource("lyngbak").(resource.ResourceWithImportState)},
		{"cronjob", appCronjobSchema(), "", []string{"app_id", "schedule"}, "cronjobs", newAppCronjobResource("lyngbak").(resource.ResourceWithImportState)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if diags := c.schema.ValidateImplementation(ctx); diags.HasError() {
				t.Fatal(diags)
			}
			checkResourceDescriptions(t, "", c.schema.Attributes)
			if c.sens != "" {
				a, ok := c.schema.Attributes[c.sens].(schema.StringAttribute)
				require(t, ok && a.Sensitive)
			}
			if got := appChildReplaceAttrs(t, c.schema); !reflect.DeepEqual(got, c.replace) {
				t.Fatalf("RequiresReplace attributes = %v, want %v", got, c.replace)
			}
			want := "Do not combine with the inline `" + c.inline + "` attribute on the app for the same app."
			require(t, strings.Contains(c.schema.MarkdownDescription, want))
			resp := &resource.ImportStateResponse{}
			c.res.ImportState(ctx, resource.ImportStateRequest{ID: "a"}, resp)
			require(t, resp.Diagnostics.HasError())
		})
	}
}

func appChildReplaceAttrs(t *testing.T, s schema.Schema) []string {
	t.Helper()
	out := replaceAttrs(t, s)
	want := int64planmodifier.RequiresReplace().Description(context.Background())
	for name, a := range s.Attributes {
		if v, ok := a.(schema.Int64Attribute); ok {
			for _, m := range v.PlanModifiers {
				if m.Description(context.Background()) == want {
					out = append(out, name)
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestAppPortRejectsFixedPort(t *testing.T) {
	ctx := context.Background()
	s := appPortSchema()
	r := newAppPortResource("lyngbak").(resource.ResourceWithValidateConfig)
	for port, wantErr := range map[int64]bool{5000: true, 8080: false} {
		vals := map[string]tftypes.Value{}
		for name, typ := range s.Type().TerraformType(ctx).(tftypes.Object).AttributeTypes {
			vals[name] = tftypes.NewValue(typ, nil)
		}
		vals["internal_port"] = tftypes.NewValue(tftypes.Number, port)
		raw := tftypes.NewValue(s.Type().TerraformType(ctx), vals)
		resp := &resource.ValidateConfigResponse{}
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: raw}}, resp)
		if resp.Diagnostics.HasError() != wantErr {
			t.Fatalf("port %d: errors=%v", port, resp.Diagnostics)
		}
	}
}

func TestDomainPair(t *testing.T) {
	cases := map[string]string{"x.com": "www.x.com", "www.x.com": "x.com", "a.b.com": "", "*.x.com": ""}
	for in, want := range cases {
		got, ok := domainPair(in)
		if got != want || ok != (want != "") {
			t.Fatalf("%s: got %q %v", in, got, ok)
		}
	}
}

func domainAdoptFixture(t *testing.T, wwwCreated string, manage *bool) *appDomainResource {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/apps/a1", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"uuid":"a1","manage_dns_records":` + strconv.FormatBool(*manage) + `}`))
	})
	mux.HandleFunc("/api/v1/apps/a1/domains", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[{"uuid":"d1","name":"x.com","created_at":"2026-01-01T10:00:00Z"},{"uuid":"d2","name":"www.x.com","created_at":"` + wwwCreated + `"}]`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	r := &appDomainResource{base{providerType: "lyngbak", suffix: "_app_domain"}}
	r.client = lyngbak.New("t", lyngbak.WithBaseURL(srv.URL), lyngbak.WithWorkspaceID("w"))
	return r
}

func TestAppDomainAdoptsAutoPair(t *testing.T) {
	manage := true
	r := domainAdoptFixture(t, "2026-01-01T10:00:02Z", &manage)
	ctx := context.Background()
	exists := &lyngbak.APIError{StatusCode: 422, Message: "name taken"}

	got, err := r.adopt(ctx, "a1", "www.x.com", exists)
	require(t, err == nil && got.UUID == "d2")
	got, err = r.adopt(ctx, "a1", "www.x.com", &lyngbak.APIError{StatusCode: 409})
	require(t, err == nil && got.UUID == "d2")
	_, err = r.adopt(ctx, "a1", "y.com", exists)
	require(t, err == exists)
	forbidden := &lyngbak.APIError{StatusCode: 403}
	_, err = r.adopt(ctx, "a1", "www.x.com", forbidden)
	require(t, err == forbidden)
	_, err = r.adopt(ctx, "a1", "www.x.com", &lyngbak.APIError{StatusCode: 500})
	require(t, err != nil)
	manage = false
	_, err = r.adopt(ctx, "a1", "www.x.com", exists)
	require(t, err == exists)
}

func TestAppDomainDoesNotAdoptOldDomain(t *testing.T) {
	manage := true
	r := domainAdoptFixture(t, "2026-01-01T15:00:00Z", &manage)
	exists := &lyngbak.APIError{StatusCode: 422, Message: "name taken"}
	_, err := r.adopt(context.Background(), "a1", "www.x.com", exists)
	require(t, err == exists)
}

func TestAppDomainDoesNotAdoptWithoutTimestamps(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/apps/a1", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"uuid":"a1","manage_dns_records":true}`))
	})
	mux.HandleFunc("/api/v1/apps/a1/domains", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[{"uuid":"d1","name":"x.com"},{"uuid":"d2","name":"www.x.com"}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := &appDomainResource{base{providerType: "lyngbak", suffix: "_app_domain"}}
	r.client = lyngbak.New("t", lyngbak.WithBaseURL(srv.URL), lyngbak.WithWorkspaceID("w"))
	exists := &lyngbak.APIError{StatusCode: 422, Message: "name taken"}
	_, err := r.adopt(context.Background(), "a1", "www.x.com", exists)
	require(t, err == exists)
}

func TestAppEnvVarRefusesDeclaredAddonKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/apps/a1", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"uuid":"a1","addons":[{"var":{"key":"MYDB_URL","value":"postgres://x"}}]}`))
	})
	mux.HandleFunc("/api/v1/apps/a1/vars", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[{"id":1,"key":"OTHER","value":"v"}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := &appEnvVarResource{base{providerType: "lyngbak", suffix: "_app_env_var"}}
	r.client = lyngbak.New("t", lyngbak.WithBaseURL(srv.URL), lyngbak.WithWorkspaceID("w"))
	ctx := context.Background()
	require(t, r.refuseAddonKey(ctx, "a1", "MYDB_URL").HasError())
	require(t, !r.refuseAddonKey(ctx, "a1", "OTHER").HasError())
	require(t, !r.refuseAddonKey(ctx, "a1", "NEW_KEY").HasError())
}

func TestSecretFileImportAcceptsNameOrFilename(t *testing.T) {
	mux := http.NewServeMux()
	files := `[{"name":"secret-file-abc12","filename":"config.json"},{"name":"secret-file-def34","filename":"/etc/app/x.conf"}]`
	mux.HandleFunc("/api/v1/apps/a1/secret_files", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(files)) })
	mux.HandleFunc("/api/v1/projects/p1/secret_files", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(files)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := lyngbak.New("t", lyngbak.WithBaseURL(srv.URL), lyngbak.WithWorkspaceID("w"))
	ctx := context.Background()
	cases := []struct {
		list    func(context.Context, string) ([]lyngbak.SecretFile, error)
		id      string
		parent  string
		name    string
		wantErr bool
	}{
		{client.SecretFiles.List, "a1/secret-file-abc12", "a1", "secret-file-abc12", false},
		{client.SecretFiles.List, "a1/config.json", "a1", "secret-file-abc12", false},
		{client.SecretFiles.List, "a1//etc/app/x.conf", "a1", "secret-file-def34", false},
		{client.SecretFiles.List, "a1/missing.json", "", "", true},
		{client.SecretFiles.List, "a1", "", "", true},
		{client.ProjectSecretFiles.List, "p1/secret-file-def34", "p1", "secret-file-def34", false},
		{client.ProjectSecretFiles.List, "p1/config.json", "p1", "secret-file-abc12", false},
		{client.ProjectSecretFiles.List, "p1/missing.json", "", "", true},
	}
	for _, c := range cases {
		parent, name, err := resolveSecretFileImport(ctx, c.id, c.list)
		if (err != nil) != c.wantErr || parent != c.parent || name != c.name {
			t.Fatalf("%s: got %q %q %v", c.id, parent, name, err)
		}
	}
}

func TestSecretFileTextNotEmpty(t *testing.T) {
	ctx := context.Background()
	want := stringvalidator.LengthAtLeast(1).Description(ctx)
	for name, s := range map[string]schema.Schema{"app": appSecretFileSchema(), "project": projectSecretFileSchema()} {
		a := s.Attributes["text"].(schema.StringAttribute)
		found := false
		for _, v := range a.Validators {
			found = found || v.Description(ctx) == want
		}
		if !found {
			t.Fatalf("%s secret file text lacks %q", name, want)
		}
	}
}

func TestProjectEnvVarRefusesServiceKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/services", func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`[{"uuid":"s1","name":"main-db","service_type":"postgres","project_id":"p1"},{"uuid":"s2","name":"other-db","service_type":"postgres","project_id":"p2"}]`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r := newProjectEnvVarResource("lyngbak").(*projectEnvVarResource)
	r.client = lyngbak.New("t", lyngbak.WithBaseURL(srv.URL), lyngbak.WithWorkspaceID("w"))
	ctx := context.Background()
	require(t, r.refuseServiceKey(ctx, "p1", "MAIN_DB_URL").HasError())
	require(t, !r.refuseServiceKey(ctx, "p1", "OTHER_DB_URL").HasError())
	require(t, !r.refuseServiceKey(ctx, "p1", "NEW_KEY").HasError())
	require(t, strings.Contains(projectEnvVarSchema().MarkdownDescription, "Do not combine with the inline `env` attribute on the project for the same project."))
}
