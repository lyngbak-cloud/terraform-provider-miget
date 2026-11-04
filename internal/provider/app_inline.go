package provider

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

type portModel struct {
	InternalPort types.Int64  `tfsdk:"internal_port"`
	Protocol     types.String `tfsdk:"protocol"`
	Public       types.Bool   `tfsdk:"public"`
}

type domainDetailModel struct {
	ID                 types.String `tfsdk:"id"`
	DNSTarget          types.String `tfsdk:"dns_target"`
	VerificationStatus types.String `tfsdk:"verification_status"`
	VerificationToken  types.String `tfsdk:"verification_token"`
}

var domainDetailAttrTypes = map[string]attr.Type{
	"id":                  types.StringType,
	"dns_target":          types.StringType,
	"verification_status": types.StringType,
	"verification_token":  types.StringType,
}

func domainDetailsFromAPI(domains []lyngbak.Domain) types.Map {
	elems := make(map[string]attr.Value, len(domains))
	for _, d := range domains {
		elems[d.Name] = types.ObjectValueMust(domainDetailAttrTypes, map[string]attr.Value{
			"id":                  types.StringValue(d.UUID),
			"dns_target":          types.StringValue(d.DNSTarget),
			"verification_status": types.StringValue(d.VerificationStatus),
			"verification_token":  types.StringValue(d.VerificationToken),
		})
	}
	return types.MapValueMust(types.ObjectType{AttrTypes: domainDetailAttrTypes}, elems)
}

type cronjobModel struct {
	Command  types.String `tfsdk:"command"`
	Schedule types.String `tfsdk:"schedule"`
}

var portAttrTypes = map[string]attr.Type{
	"internal_port": types.Int64Type,
	"protocol":      types.StringType,
	"public":        types.BoolType,
}

var cronjobAttrTypes = map[string]attr.Type{
	"command":  types.StringType,
	"schedule": types.StringType,
}

func envAttribute(single string) schema.MapAttribute {
	return schema.MapAttribute{
		Optional:    true,
		Sensitive:   true,
		ElementType: types.StringType,
		MarkdownDescription: "Environment variables, name to value. Authoritative when set: variables not listed are deleted. When omitted, existing variables are not managed; removing the attribute leaves them in place. " +
			"Add-on connection variables (`<NAME>_URL`, and `DATABASE_URL` or `REDIS_URL` when the platform set them) are managed by the platform: they are not shown here, never deleted, and may not be listed. " +
			"Do not combine with `" + single + "` resources for the same object.",
	}
}

func idMapAttribute(desc string) schema.MapAttribute {
	return schema.MapAttribute{Computed: true, ElementType: types.StringType, MarkdownDescription: desc}
}

func appInlineAttributes() map[string]schema.Attribute {
	nonEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	return map[string]schema.Attribute{
		"env": envAttribute("_app_env_var"),
		"secret_files": schema.MapAttribute{
			Optional:            true,
			Sensitive:           true,
			ElementType:         types.StringType,
			Validators:          []validator.Map{mapvalidator.ValueStringsAre(nonEmpty...)},
			MarkdownDescription: "Secret files, path to content. Authoritative when set: files not listed are deleted. The content is write-only: the API never returns it, so content changed outside Terraform is not detected, while a deleted file is recreated. When omitted, existing files are not managed.",
		},
		"secret_file_names": idMapAttribute("API names of the files in `secret_files`, keyed by path."),
		"ports": schema.SetNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Additional TCP/UDP ports. Port `5000` is the app's fixed HTTP port: it cannot be removed and is not managed here. Authoritative when set: other ports not listed are removed. When omitted, existing ports are not managed.",
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"internal_port": schema.Int64Attribute{
					Required:            true,
					MarkdownDescription: "Port the app listens on, 1-65535, except `5000`, which is reserved for the fixed HTTP port.",
					Validators:          []validator.Int64{int64validator.Between(1, 65535)},
				},
				"protocol": schema.StringAttribute{
					Required:            true,
					MarkdownDescription: "`tcp` or `udp`.",
					Validators:          []validator.String{stringvalidator.OneOf("tcp", "udp")},
				},
				"public": schema.BoolAttribute{
					Required:            true,
					MarkdownDescription: "Expose the port on a public endpoint.",
				},
			}},
		},
		"port_ids": idMapAttribute("API IDs of the ports in `ports`, keyed by `internal_port/protocol`."),
		"domains": schema.SetAttribute{
			Optional:            true,
			ElementType:         types.StringType,
			Validators:          []validator.Set{setvalidator.ValueStringsAre(nonEmpty...)},
			MarkdownDescription: "Custom domain names. Authoritative when set: domains not listed are removed. When omitted, existing domains are not managed. With `manage_dns_records` enabled, the API adds `www.<apex>` for an apex domain (one dot) and the apex for a `www.` domain, so both must be listed.",
		},
		"domain_ids": idMapAttribute("UUIDs of the domains in `domains`, keyed by domain name."),
		"domain_details": schema.MapNestedAttribute{
			Computed:            true,
			MarkdownDescription: "DNS and verification details of the domains in `domains`, keyed by domain name. `dns_target` and the verification fields fill in once the platform has issued them, and values may change on refresh as verification progresses. Null when `domains` is not managed.",
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"id": schema.StringAttribute{
					Computed:            true,
					MarkdownDescription: "Domain UUID.",
				},
				"dns_target": schema.StringAttribute{
					Computed:            true,
					MarkdownDescription: "DNS target to point the domain at. Empty until the platform has issued it.",
				},
				"verification_status": schema.StringAttribute{
					Computed:            true,
					MarkdownDescription: "Verification status: `pending`, `in_progress`, `verified` or `failed`.",
				},
				"verification_token": schema.StringAttribute{
					Computed:            true,
					MarkdownDescription: "Token to publish as a TXT record at `_migetapp-verify.<domain>`. Empty once verification no longer needs it.",
				},
			}},
		},
		"cronjobs": schema.MapNestedAttribute{
			Optional:            true,
			MarkdownDescription: "Cron jobs, keyed by label. Authoritative when set: jobs not listed are deleted. When omitted, existing jobs are not managed.",
			NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
				"command": schema.StringAttribute{
					Required:            true,
					MarkdownDescription: "Command to run. Changing it updates the job in place.",
					Validators:          nonEmpty,
				},
				"schedule": schema.StringAttribute{
					Required:            true,
					MarkdownDescription: "Cron expression, for example `*/30 * * * *`. Changing it deletes and recreates the job.",
					Validators:          nonEmpty,
				},
			}},
		},
		"cronjob_ids": idMapAttribute("UUIDs of the jobs in `cronjobs`, keyed by label."),
	}
}

func stringMap(m types.Map) map[string]string {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	out := map[string]string{}
	for k, v := range m.Elements() {
		out[k] = v.(types.String).ValueString()
	}
	return out
}

func mapFromStrings(in map[string]string) types.Map {
	elems := make(map[string]attr.Value, len(in))
	for k, v := range in {
		elems[k] = types.StringValue(v)
	}
	return types.MapValueMust(types.StringType, elems)
}

func stringSet(s types.Set) []string {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	out := []string{}
	for _, v := range s.Elements() {
		out = append(out, v.(types.String).ValueString())
	}
	return out
}

func setFromStrings(in []string) types.Set {
	elems := make([]attr.Value, 0, len(in))
	for _, v := range in {
		elems = append(elems, types.StringValue(v))
	}
	return types.SetValueMust(types.StringType, elems)
}

func portsFromSet(s types.Set) []portModel {
	if s.IsNull() || s.IsUnknown() {
		return nil
	}
	out := []portModel{}
	for _, v := range s.Elements() {
		o := v.(types.Object)
		if o.IsNull() || o.IsUnknown() {
			continue
		}
		a := o.Attributes()
		out = append(out, portModel{
			InternalPort: a["internal_port"].(types.Int64),
			Protocol:     a["protocol"].(types.String),
			Public:       a["public"].(types.Bool),
		})
	}
	return out
}

func portsToSet(in []portModel) types.Set {
	elems := make([]attr.Value, 0, len(in))
	for _, p := range in {
		elems = append(elems, types.ObjectValueMust(portAttrTypes, map[string]attr.Value{
			"internal_port": p.InternalPort, "protocol": p.Protocol, "public": p.Public,
		}))
	}
	return types.SetValueMust(types.ObjectType{AttrTypes: portAttrTypes}, elems)
}

func cronjobsFromMap(m types.Map) map[string]cronjobModel {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	out := map[string]cronjobModel{}
	for k, v := range m.Elements() {
		a := v.(types.Object).Attributes()
		out[k] = cronjobModel{Command: a["command"].(types.String), Schedule: a["schedule"].(types.String)}
	}
	return out
}

func cronjobsToMap(in map[string]cronjobModel) types.Map {
	elems := make(map[string]attr.Value, len(in))
	for k, c := range in {
		elems[k] = types.ObjectValueMust(cronjobAttrTypes, map[string]attr.Value{"command": c.Command, "schedule": c.Schedule})
	}
	return types.MapValueMust(types.ObjectType{AttrTypes: cronjobAttrTypes}, elems)
}

func portKey(p portModel) string {
	return fmt.Sprintf("%d/%s", p.InternalPort.ValueInt64(), p.Protocol.ValueString())
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func reconcileStrings(prior, plan map[string]string) (create, update map[string]string, del []string) {
	if plan == nil {
		return nil, nil, nil
	}
	create, update = map[string]string{}, map[string]string{}
	for k, v := range plan {
		old, ok := prior[k]
		switch {
		case !ok:
			create[k] = v
		case old != v:
			update[k] = v
		}
	}
	for _, k := range sortedKeys(prior) {
		if _, ok := plan[k]; !ok {
			del = append(del, k)
		}
	}
	return create, update, del
}

func reconcileEnv(prior, plan map[string]string) (create, update map[string]string, del []string) {
	return reconcileStrings(prior, plan)
}

func reconcileSecretFiles(prior, plan map[string]string) (create, update map[string]string, del []string) {
	return reconcileStrings(prior, plan)
}

func reconcilePorts(prior, plan []portModel) (add, remove []portModel, toggle []portModel) {
	if plan == nil {
		return nil, nil, nil
	}
	have := map[string]portModel{}
	for _, p := range prior {
		have[portKey(p)] = p
	}
	want := map[string]bool{}
	for _, p := range plan {
		want[portKey(p)] = true
		old, ok := have[portKey(p)]
		switch {
		case !ok:
			add = append(add, p)
		case old.Public.ValueBool() != p.Public.ValueBool():
			toggle = append(toggle, p)
		}
	}
	for _, p := range prior {
		if !want[portKey(p)] {
			remove = append(remove, p)
		}
	}
	return add, remove, toggle
}

func reconcileDomains(prior, plan []string) (add, remove []string) {
	if plan == nil {
		return nil, nil
	}
	have, want := map[string]bool{}, map[string]bool{}
	for _, d := range prior {
		have[d] = true
	}
	for _, d := range plan {
		want[d] = true
		if !have[d] {
			add = append(add, d)
		}
	}
	for _, d := range prior {
		if !want[d] {
			remove = append(remove, d)
		}
	}
	return add, remove
}

func reconcileCronjobs(prior, plan map[string]cronjobModel) (create map[string]cronjobModel, update map[string]cronjobModel, del []string) {
	if plan == nil {
		return nil, nil, nil
	}
	create, update = map[string]cronjobModel{}, map[string]cronjobModel{}
	for _, k := range sortedKeys(prior) {
		want, ok := plan[k]
		if !ok || want.Schedule.ValueString() != prior[k].Schedule.ValueString() {
			del = append(del, k)
		}
	}
	for k, want := range plan {
		old, ok := prior[k]
		switch {
		case !ok || old.Schedule.ValueString() != want.Schedule.ValueString():
			create[k] = want
		case old.Command.ValueString() != want.Command.ValueString():
			update[k] = want
		}
	}
	return create, update, del
}

func secretFilesFromAPI(prior map[string]string, files []lyngbak.SecretFile) (content, names map[string]string) {
	content, names = map[string]string{}, map[string]string{}
	for _, f := range files {
		content[f.Filename] = prior[f.Filename]
		names[f.Filename] = f.Name
	}
	return content, names
}

type varsAPI struct {
	list     func(context.Context) ([]lyngbak.Variable, error)
	platform func(context.Context) (keys, urls map[string]bool, err error)
	create   func(ctx context.Context, key, value string) error
	update   func(ctx context.Context, key, value string) error
	del      func(ctx context.Context, key string) error
}

var platformURLKeys = map[string]bool{"DATABASE_URL": true, "REDIS_URL": true}

func platformVarKeys(vars []lyngbak.Variable, keys, urls map[string]bool) map[string]bool {
	values := map[string]bool{}
	for u := range urls {
		values[u] = true
	}
	out := map[string]bool{}
	for _, v := range vars {
		if keys[v.Key] {
			out[v.Key] = true
			values[v.Value] = true
		}
	}
	for _, v := range vars {
		if platformURLKeys[v.Key] && values[v.Value] {
			out[v.Key] = true
		}
	}
	return out
}

func addonVarSources(addons []lyngbak.Addon) (keys, urls map[string]bool) {
	keys, urls = map[string]bool{}, map[string]bool{}
	for _, a := range addons {
		if k, ok := a.Var["key"].(string); ok && k != "" {
			keys[k] = true
		}
		if v, ok := a.Var["value"].(string); ok && v != "" {
			urls[v] = true
		}
		if internal, ok := a.ConnectionDetails["internal"].(map[string]any); ok {
			if u, ok := internal["connection_url"].(string); ok && u != "" {
				urls[u] = true
			}
		}
	}
	return keys, urls
}

func serviceVarKeys(services []lyngbak.Service, projectID string) map[string]bool {
	keys := map[string]bool{}
	for _, s := range services {
		if s.ProjectID != projectID || s.ServiceType == "shared_storage" {
			continue
		}
		keys[strings.ToUpper(strings.ReplaceAll(s.Name, "-", "_"))+"_URL"] = true
	}
	return keys
}

func appVarsAPI(c *lyngbak.Client, uuid string, app *lyngbak.App) varsAPI {
	return varsAPI{
		list: func(ctx context.Context) ([]lyngbak.Variable, error) { return c.Vars.List(ctx, uuid) },
		platform: func(ctx context.Context) (map[string]bool, map[string]bool, error) {
			a := app
			if a == nil {
				got, err := c.Apps.Get(ctx, uuid)
				if err != nil {
					return nil, nil, err
				}
				a = got
			}
			keys, urls := addonVarSources(a.Addons)
			return keys, urls, nil
		},
		create: func(ctx context.Context, k, v string) error {
			return c.Vars.Create(ctx, uuid, k, v)
		},
		update: func(ctx context.Context, k, v string) error {
			return c.Vars.Update(ctx, uuid, &lyngbak.UpdateAppVarRequest{Key: k, Value: v})
		},
		del: func(ctx context.Context, k string) error { return c.Vars.Delete(ctx, uuid, k) },
	}
}

func projectVarsAPI(c *lyngbak.Client, id string) varsAPI {
	return varsAPI{
		list: func(ctx context.Context) ([]lyngbak.Variable, error) { return c.ProjectVars.List(ctx, id) },
		platform: func(ctx context.Context) (map[string]bool, map[string]bool, error) {
			services, err := c.Services.List(ctx)
			if err != nil {
				return nil, nil, err
			}
			return serviceVarKeys(services, id), nil, nil
		},
		create: func(ctx context.Context, k, v string) error {
			return c.ProjectVars.Create(ctx, id, k, v)
		},
		update: func(ctx context.Context, k, v string) error {
			return c.ProjectVars.Update(ctx, id, k, v)
		},
		del: func(ctx context.Context, k string) error { return c.ProjectVars.Delete(ctx, id, k) },
	}
}

func (api varsAPI) userVars(ctx context.Context) (map[string]string, map[string]bool, diag.Diagnostics) {
	vars, err := api.list(ctx)
	if err != nil {
		return nil, nil, diagFromError("Unable to list environment variables", err)
	}
	keys, urls, err := api.platform(ctx)
	if err != nil {
		return nil, nil, diagFromError("Unable to read add-on connection variables", err)
	}
	excluded := platformVarKeys(vars, keys, urls)
	out := map[string]string{}
	for _, v := range vars {
		if !excluded[v.Key] {
			out[v.Key] = v.Value
		}
	}
	return out, excluded, nil
}

func syncEnv(ctx context.Context, api varsAPI, prior, plan types.Map) diag.Diagnostics {
	want := stringMap(plan)
	if want == nil {
		return nil
	}
	current, excluded, diags := api.userVars(ctx)
	if diags.HasError() {
		return diags
	}
	for _, k := range sortedKeys(want) {
		if excluded[k] {
			diags.AddAttributeError(path.Root("env"), "Add-on connection variable in env",
				fmt.Sprintf("%s is set by an add-on and managed by the platform; remove it from env.", k))
		}
	}
	if diags.HasError() {
		return diags
	}
	have := stringMap(prior)
	if have == nil {
		have = current
	}
	create, update, del := reconcileEnv(have, want)
	for _, k := range del {
		if excluded[k] {
			continue
		}
		if err := api.del(ctx, k); err != nil && !lyngbak.IsNotFound(err) {
			return diagFromError("Unable to delete environment variable "+k, err)
		}
	}
	for _, k := range sortedKeys(update) {
		if err := api.update(ctx, k, update[k]); err != nil {
			return diagFromError("Unable to update environment variable "+k, err)
		}
	}
	for _, k := range sortedKeys(create) {
		if err := api.create(ctx, k, create[k]); err != nil {
			return diagFromError("Unable to create environment variable "+k, err)
		}
	}
	return nil
}

func readEnv(ctx context.Context, api varsAPI, m *types.Map, imported bool) diag.Diagnostics {
	if m.IsNull() && !imported {
		return nil
	}
	vars, _, diags := api.userVars(ctx)
	if diags.HasError() || (imported && len(vars) == 0) {
		return diags
	}
	*m = mapFromStrings(vars)
	return nil
}

func appEnvRequest(m types.Map) []lyngbak.AppVarAttribute {
	env := stringMap(m)
	var out []lyngbak.AppVarAttribute
	for _, k := range sortedKeys(env) {
		out = append(out, lyngbak.AppVarAttribute{Key: k, Value: env[k]})
	}
	return out
}

func appEnvStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	return syncEnv(ctx, appVarsAPI(c, uuid, nil), state.Env, plan.Env)
}

func appSecretFilesStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	want := stringMap(plan.SecretFiles)
	if want == nil {
		return nil
	}
	have, names := stringMap(state.SecretFiles), stringMap(state.SecretFileNames)
	if have == nil {
		files, err := c.SecretFiles.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list secret files", err)
		}
		have, names = secretFilesFromAPI(nil, files)
	}
	create, update, del := reconcileSecretFiles(have, want)
	for _, f := range del {
		if err := c.SecretFiles.Delete(ctx, uuid, names[f]); err != nil && !lyngbak.IsNotFound(err) {
			return diagFromError("Unable to delete secret file "+f, err)
		}
	}
	for _, f := range sortedKeys(update) {
		if _, err := c.SecretFiles.Update(ctx, uuid, names[f], &lyngbak.SecretFileRequest{Text: update[f]}); err != nil {
			return diagFromError("Unable to update secret file "+f, err)
		}
	}
	for _, f := range sortedKeys(create) {
		if _, err := c.SecretFiles.Create(ctx, uuid, &lyngbak.SecretFileRequest{Filename: f, Text: create[f]}); err != nil {
			return diagFromError("Unable to create secret file "+f, err)
		}
	}
	return nil
}

const fixedPort = 5000

func portsFromAPI(ports []lyngbak.Port) ([]portModel, map[string]string) {
	out, ids := []portModel{}, map[string]string{}
	for _, p := range ports {
		m := newPortModel(p.InternalPort, p.Protocol, p.Public)
		if p.InternalPort == fixedPort {
			continue
		}
		out = append(out, m)
		ids[portKey(m)] = strconv.FormatInt(p.ID, 10)
	}
	return out, ids
}

func newPortModel(n int64, protocol string, public bool) portModel {
	return portModel{InternalPort: types.Int64Value(n), Protocol: types.StringValue(protocol), Public: types.BoolValue(public)}
}

func portID(ids map[string]string, p portModel) (int64, diag.Diagnostics) {
	id, err := strconv.ParseInt(ids[portKey(p)], 10, 64)
	if err != nil {
		var d diag.Diagnostics
		d.AddError("Unknown port ID", fmt.Sprintf("no ID recorded for port %s", portKey(p)))
		return 0, d
	}
	return id, nil
}

func appPortsStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	want := portsFromSet(plan.Ports)
	if want == nil {
		return nil
	}
	have, ids := portsFromSet(state.Ports), stringMap(state.PortIDs)
	if have == nil {
		ports, err := c.Ports.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list ports", err)
		}
		have, ids = portsFromAPI(ports)
	}
	add, remove, toggle := reconcilePorts(have, want)
	for _, p := range remove {
		id, diags := portID(ids, p)
		if diags.HasError() {
			return diags
		}
		if err := c.Ports.Delete(ctx, uuid, id); err != nil && !lyngbak.IsNotFound(err) {
			return diagFromError("Unable to delete port "+portKey(p), err)
		}
	}
	for _, p := range toggle {
		id, diags := portID(ids, p)
		if diags.HasError() {
			return diags
		}
		var err error
		if p.Public.ValueBool() {
			_, err = c.Ports.ExposePublicly(ctx, uuid, id)
		} else {
			_, err = c.Ports.MakePrivate(ctx, uuid, id)
		}
		if err != nil {
			return diagFromError("Unable to change port "+portKey(p), err)
		}
	}
	for _, p := range add {
		_, err := c.Ports.Create(ctx, uuid, &lyngbak.CreateAppPortRequest{
			InternalPort: p.InternalPort.ValueInt64(), Protocol: p.Protocol.ValueString(), Public: lyngbak.Ptr(p.Public.ValueBool()),
		})
		if err != nil {
			return diagFromError("Unable to create port "+portKey(p), err)
		}
	}
	return nil
}

func domainsFromAPI(domains []lyngbak.Domain) ([]string, map[string]string) {
	names, ids := []string{}, map[string]string{}
	for _, d := range domains {
		names = append(names, d.Name)
		ids[d.Name] = d.UUID
	}
	return names, ids
}

func appDomainsStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	want := stringSet(plan.Domains)
	if want == nil {
		return nil
	}
	have, ids := stringSet(state.Domains), stringMap(state.DomainIDs)
	if have == nil {
		domains, err := c.Domains.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list domains", err)
		}
		have, ids = domainsFromAPI(domains)
	}
	app, err := c.Apps.Get(ctx, uuid)
	if err != nil {
		return diagFromError("Unable to read app", err)
	}
	if missing := domainPairsMissing(want); app.ManageDNSRecords && len(missing) > 0 {
		var d diag.Diagnostics
		d.AddAttributeError(path.Root("domains"), "Incomplete domain pairs",
			fmt.Sprintf("manage_dns_records is enabled, so the API creates the www/apex pair of every apex or www domain. Add %s to domains.", strings.Join(missing, ", ")))
		return d
	}
	add, remove := reconcileDomains(have, want)
	for _, d := range remove {
		if err := c.Domains.Delete(ctx, uuid, ids[d]); err != nil && !lyngbak.IsNotFound(err) {
			return diagFromError("Unable to delete domain "+d, err)
		}
	}
	for _, d := range add {
		current, err := c.Domains.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list domains", err)
		}
		if names, _ := domainsFromAPI(current); slices.Contains(names, d) {
			continue
		}
		if _, err := c.Domains.Create(ctx, uuid, d); err != nil {
			return diagFromError("Unable to create domain "+d, err)
		}
	}
	return nil
}

func domainPair(n string) (string, bool) {
	switch {
	case strings.HasPrefix(n, "www."):
		return strings.TrimPrefix(n, "www."), true
	case !strings.HasPrefix(n, "*.") && strings.Count(n, ".") == 1:
		return "www." + n, true
	}
	return "", false
}

func domainPairsMissing(names []string) []string {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	var missing []string
	for _, n := range names {
		if pair, ok := domainPair(n); ok && !set[pair] {
			missing = append(missing, pair)
		}
	}
	sort.Strings(missing)
	return missing
}

func cronjobsFromAPI(jobs []lyngbak.Cronjob) (map[string]cronjobModel, map[string]string) {
	out, ids := map[string]cronjobModel{}, map[string]string{}
	for _, j := range jobs {
		if _, seen := out[j.Label]; seen {
			continue
		}
		out[j.Label] = cronjobModel{Command: types.StringValue(j.Command), Schedule: types.StringValue(j.CronExpression)}
		ids[j.Label] = j.UUID
	}
	return out, ids
}

func appCronjobsStep(ctx context.Context, c *lyngbak.Client, uuid string, plan, state appModel) diag.Diagnostics {
	want := cronjobsFromMap(plan.Cronjobs)
	if want == nil {
		return nil
	}
	have, ids := cronjobsFromMap(state.Cronjobs), stringMap(state.CronjobIDs)
	if have == nil {
		jobs, err := c.Cronjobs.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list cron jobs", err)
		}
		have, ids = cronjobsFromAPI(jobs)
	}
	create, update, del := reconcileCronjobs(have, want)
	for _, label := range del {
		if err := c.Cronjobs.Delete(ctx, uuid, ids[label]); err != nil && !lyngbak.IsNotFound(err) {
			return diagFromError("Unable to delete cron job "+label, err)
		}
	}
	for _, label := range sortedKeys(update) {
		if _, err := c.Cronjobs.Update(ctx, uuid, ids[label], &lyngbak.UpdateAppCronjobRequest{Command: update[label].Command.ValueString()}); err != nil {
			return diagFromError("Unable to update cron job "+label, err)
		}
	}
	for _, label := range sortedKeys(create) {
		j := create[label]
		_, err := c.Cronjobs.Create(ctx, uuid, &lyngbak.CreateAppCronjobRequest{
			Label: label, ScheduleType: "cron", Cron: j.Schedule.ValueString(), Command: j.Command.ValueString(),
		})
		if err != nil {
			return diagFromError("Unable to create cron job "+label, err)
		}
	}
	return nil
}

func readAppInline(ctx context.Context, c *lyngbak.Client, app *lyngbak.App, m *appModel, imported bool) diag.Diagnostics {
	uuid := app.UUID
	diags := readEnv(ctx, appVarsAPI(c, uuid, app), &m.Env, imported)
	if diags.HasError() {
		return diags
	}
	if !m.SecretFiles.IsNull() || imported {
		files, err := c.SecretFiles.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list secret files", err)
		}
		if !imported || len(files) > 0 {
			content, names := secretFilesFromAPI(stringMap(m.SecretFiles), files)
			m.SecretFiles, m.SecretFileNames = mapFromStrings(content), mapFromStrings(names)
		}
	}
	if !m.Ports.IsNull() || imported {
		ports, err := c.Ports.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list ports", err)
		}
		out, ids := portsFromAPI(ports)
		if !imported || len(out) > 0 {
			m.Ports, m.PortIDs = portsToSet(out), mapFromStrings(ids)
		}
	}
	if !m.Domains.IsNull() || imported {
		domains, err := c.Domains.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list domains", err)
		}
		if !imported || len(domains) > 0 {
			names, ids := domainsFromAPI(domains)
			m.Domains, m.DomainIDs = setFromStrings(names), mapFromStrings(ids)
			m.DomainDetails = domainDetailsFromAPI(domains)
		}
	}
	if !m.Cronjobs.IsNull() || imported {
		jobs, err := c.Cronjobs.List(ctx, uuid)
		if err != nil {
			return diagFromError("Unable to list cron jobs", err)
		}
		if !imported || len(jobs) > 0 {
			out, ids := cronjobsFromAPI(jobs)
			m.Cronjobs, m.CronjobIDs = cronjobsToMap(out), mapFromStrings(ids)
		}
	}
	return nil
}

var inlineIDAttributes = map[string]string{
	"secret_files": "secret_file_names",
	"ports":        "port_ids",
	"domains":      "domain_ids",
	"cronjobs":     "cronjob_ids",
}

func planInlineIDs(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	for coll, ids := range inlineIDAttributes {
		var plan, state, stateIDs attr.Value
		resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(coll), &plan)...)
		if resp.Diagnostics.HasError() {
			return
		}
		switch {
		case plan.IsNull():
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(ids), types.MapNull(types.StringType))...)
			if coll == "domains" {
				resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("domain_details"), types.MapNull(types.ObjectType{AttrTypes: domainDetailAttrTypes}))...)
			}
		case req.State.Raw.IsNull() || plan.IsUnknown():
		default:
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(coll), &state)...)
			resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(ids), &stateIDs)...)
			if !resp.Diagnostics.HasError() && plan.Equal(state) && !stateIDs.IsNull() {
				resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(ids), stateIDs)...)
			}
		}
	}
}

func nullUnknownInlineIDs(m *appModel) {
	for _, v := range []*types.Map{&m.SecretFileNames, &m.PortIDs, &m.DomainIDs, &m.CronjobIDs} {
		if v.IsUnknown() {
			*v = types.MapNull(types.StringType)
		}
	}
	if m.DomainDetails.IsUnknown() {
		m.DomainDetails = types.MapNull(types.ObjectType{AttrTypes: domainDetailAttrTypes})
	}
}

func validateInlinePorts(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var ports types.Set
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("ports"), &ports)...)
	seen := map[string]bool{}
	for _, p := range portsFromSet(ports) {
		if p.InternalPort.IsUnknown() || p.Protocol.IsUnknown() {
			continue
		}
		key := portKey(p)
		switch {
		case p.InternalPort.ValueInt64() == fixedPort:
			resp.Diagnostics.AddAttributeError(path.Root("ports"), "Fixed port in ports",
				"Port 5000 is the app's fixed HTTP port; it always exists and cannot be managed in ports.")
		case seen[key]:
			resp.Diagnostics.AddAttributeError(path.Root("ports"), "Duplicate port",
				fmt.Sprintf("%s is listed more than once.", key))
		}
		seen[key] = true
	}
}
