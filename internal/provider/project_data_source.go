package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/datasourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ datasource.DataSourceWithConfigure        = &projectDataSource{}
	_ datasource.DataSourceWithConfigValidators = &projectDataSource{}
)

type projectDataSource struct {
	dsBase
}

func newProjectDataSource(providerType string) datasource.DataSource {
	return &projectDataSource{dsBase{providerType: providerType, suffix: "_project"}}
}

func (d *projectDataSource) ConfigValidators(context.Context) []datasource.ConfigValidator {
	return []datasource.ConfigValidator{
		datasourcevalidator.ExactlyOneOf(path.MatchRoot("id"), path.MatchRoot("name")),
	}
}

func (d *projectDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Miget project by ID or name.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project UUID. Set exactly one of `id` or `name`."},
			"name":        schema.StringAttribute{Optional: true, Computed: true, MarkdownDescription: "Project name. Set exactly one of `id` or `name`."},
			"description": schema.StringAttribute{Computed: true, MarkdownDescription: "Project description."},
		},
	}
}

func (d *projectDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg projectModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var found *lyngbak.Project
	if !cfg.ID.IsNull() {
		got, err := d.client.Projects.Get(ctx, cfg.ID.ValueString())
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to read project", err)...)
			return
		}
		found = got
	} else {
		all, err := d.client.Projects.List(ctx)
		if err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to list projects", err)...)
			return
		}
		var matches []lyngbak.Project
		for _, p := range all {
			if p.Name == cfg.Name.ValueString() {
				matches = append(matches, p)
			}
		}
		if len(matches) != 1 {
			resp.Diagnostics.AddError("Unable to find project", fmt.Sprintf("expected exactly one project named %q, found %d", cfg.Name.ValueString(), len(matches)))
			return
		}
		found = &matches[0]
	}
	var out projectModel
	projectFromAPI(&out, found)
	resp.Diagnostics.Append(resp.State.Set(ctx, &out)...)
}
