package provider

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure        = &logReceiverResource{}
	_ resource.ResourceWithImportState      = &logReceiverResource{}
	_ resource.ResourceWithMoveState        = &logReceiverResource{}
	_ resource.ResourceWithConfigValidators = &logReceiverResource{}
	_ resource.ResourceWithValidateConfig   = &logReceiverResource{}
)

var (
	logSources        = []string{"app", "worker", "cron", "http", "lifecycle", "platform", "database"}
	defaultLogSources = []string{"app", "worker", "cron", "http", "lifecycle", "platform"}
)

var logCredentialFields = map[string][]string{
	"basic":   {"username", "password"},
	"api_key": {"api_key"},
	"aws":     {"access_key_id", "secret_access_key", "region", "service"},
}

var logCredentialTypes = map[string]attr.Type{
	"type":              types.StringType,
	"username":          types.StringType,
	"password":          types.StringType,
	"api_key":           types.StringType,
	"access_key_id":     types.StringType,
	"secret_access_key": types.StringType,
	"region":            types.StringType,
	"service":           types.StringType,
}

var logSettingTypes = map[string]attr.Type{
	"index":      types.StringType,
	"mode":       types.StringType,
	"pipeline":   types.StringType,
	"parse_json": types.BoolType,
	"json_field": types.StringType,
}

type logReceiverResource struct {
	base
}

func newLogReceiverResource(providerType string) resource.Resource {
	return &logReceiverResource{base{providerType: providerType, suffix: "_log_receiver"}}
}

type logReceiverModel struct {
	ID            types.String `tfsdk:"id"`
	Name          types.String `tfsdk:"name"`
	Kind          types.String `tfsdk:"kind"`
	Enabled       types.Bool   `tfsdk:"enabled"`
	DefaultOn     types.Bool   `tfsdk:"default_on"`
	Sources       types.Set    `tfsdk:"sources"`
	Endpoint      types.String `tfsdk:"endpoint"`
	TargetAppID   types.String `tfsdk:"target_app_id"`
	TargetPort    types.Int64  `tfsdk:"target_port"`
	TargetScheme  types.String `tfsdk:"target_scheme"`
	Settings      types.Object `tfsdk:"settings"`
	Credentials   types.Object `tfsdk:"credentials"`
	CACertificate types.String `tfsdk:"ca_certificate"`
	TLSServerName types.String `tfsdk:"tls_server_name"`
	Projects      types.Map    `tfsdk:"projects"`
	Apps          types.Map    `tfsdk:"apps"`
	Services      types.Map    `tfsdk:"services"`
}

func logSwitchAttribute(what string) schema.MapAttribute {
	return schema.MapAttribute{
		Optional:            true,
		ElementType:         types.StringType,
		MarkdownDescription: what + " UUIDs, each set to `on` or `off` for this receiver. Only the ones named here are managed; remove one to let it inherit again.",
		Validators:          []validator.Map{mapvalidator.ValueStringsAre(stringvalidator.OneOf(logOn, logOff))},
	}
}

func logReceiverSchema() schema.Schema {
	notEmpty := []validator.String{stringvalidator.LengthAtLeast(1)}
	return schema.Schema{
		MarkdownDescription: "Sends the logs of a workspace to an OpenSearch or Elasticsearch you run or rent, and turns that on or off for single projects, apps and services. " +
			"The closest setting wins: first the app or service, then its project, then `default_on` for the workspace.\n\n" +
			"The workspace needs a paid app, service or resource. The token must be a personal API token with the `workspace:integrations` permission and access to every project; a workspace API token cannot hold that permission.\n\n" +
			"**Projects, apps and services.** The resource manages only the ones named in `projects`, `apps` and `services`, and shows no difference for settings made elsewhere. A `null` value counts as not named. " +
			"One that is removed from the configuration inherits again. Settings are not imported: after an import, the next apply writes the ones in the configuration. " +
			"Manage each receiver in one resource only. If the same receiver is imported into two and both name the same project, app or service, each apply overwrites the other.\n\n" +
			"A new app exists before its own setting is written, so with `default_on` or its project on, its first lines can be sent although it is set to `off` here. To keep them out, put the app in a project that is already `off`.\n\n" +
			"When `target_app_id` changes in the same apply as an `on` that moves between a project and its apps or services, or to or from `default_on`, those apps and services can be off for a moment. Their new lines are then not sent, and lines still waiting for the receiver can be lost. Change the two in separate applies to avoid that.\n\n" +
			"**Deleting and replacing.** Both delete the lines still waiting for the receiver. If a new receiver cannot be finished because a setting is refused, it is deleted again.\n\n" +
			"**Free tier.** Logs of a free app or service are never sent. The platform turns every receiver off for it, which is not shown as a difference. " +
			"`on` for a free app or service cannot apply yet: it gives a warning, stays in state, and is written by the first apply after an upgrade. " +
			"A project whose apps and services are all free cannot be set to `on`; the API refuses it. " +
			"An app or service that was free stays off after an upgrade, also with `default_on`, until it is set to `on`. " +
			"An `off` in the configuration is written once more after an upgrade, to make the platform's off your own setting.\n\n" +
			"**Credentials.** The API never returns them, so they are kept from the configuration in the Terraform state; protect the state accordingly. " +
			"No field except `type` can be imported or checked for changes made elsewhere, and that includes `username`, `region` and `service`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "Log receiver UUID.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Name, unique within the workspace. Must not start or end with whitespace.",
				Validators: []validator.String{stringvalidator.RegexMatches(
					regexp.MustCompile(`^\S(.*\S)?$`),
					"must not be empty or start or end with whitespace",
				)},
			},
			"kind": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("opensearch"),
				MarkdownDescription: "Kind of receiver. Only `opensearch`, the default, which also covers Elasticsearch. Changing it replaces the receiver.",
				Validators:          []validator.String{stringvalidator.OneOf("opensearch")},
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"enabled": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "`false` pauses the receiver and keeps where it is on. Lines written during a pause are not sent later. Defaults to `true`.",
			},
			"default_on": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             booldefault.StaticBool(true),
				MarkdownDescription: "Whether it is on for the workspace, and so for everything without a setting of its own. Defaults to `true`.",
			},
			"sources": schema.SetAttribute{
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Default:             setdefault.StaticValue(stringSetFromAPI(defaultLogSources)),
				MarkdownDescription: "What to send, one or more of `app`, `worker`, `cron`, `http`, `lifecycle`, `platform`, `database`. Defaults to all except `database`.",
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(logSources...)),
				},
			},
			"endpoint": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Public `https` URL without a user name, query string or fragment. Set either this or `target_app_id`.",
				Validators:          notEmpty,
			},
			"target_app_id": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "UUID of an app of this workspace to send to instead of a public endpoint, in lowercase. It must run on a resource and not be attached to a private network, and gets only the logs of its own region. Logs of the app itself and of its stack are never sent to it. It also receives the credentials, wherever it is moved later, so whoever can deploy it can read them. Needs `target_port` and `target_scheme`.",
				Validators: []validator.String{stringvalidator.RegexMatches(
					regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`),
					"must be a UUID in lowercase",
				)},
			},
			"target_port": schema.Int64Attribute{
				Optional:            true,
				MarkdownDescription: "Port of `target_app_id`.",
				Validators:          []validator.Int64{int64validator.Between(1, 65535)},
			},
			"target_scheme": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "`http` or `https` for `target_app_id`.",
				Validators:          []validator.String{stringvalidator.OneOf("http", "https")},
			},
			"settings": schema.SingleNestedAttribute{
				Required:            true,
				MarkdownDescription: "How the lines are written.",
				Attributes: map[string]schema.Attribute{
					"index": schema.StringAttribute{
						Required:            true,
						MarkdownDescription: "Index name in lowercase. It may hold `{app}`, `{project}` and `{date}`.",
						Validators:          notEmpty,
					},
					"mode": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("index"),
						MarkdownDescription: "`index` or `data_stream`. Defaults to `index`.",
						Validators:          []validator.String{stringvalidator.OneOf("index", "data_stream")},
					},
					"pipeline": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString(""),
						MarkdownDescription: "Name of an ingest pipeline to use. Empty, the default, uses none.",
					},
					"parse_json": schema.BoolAttribute{
						Optional:            true,
						Computed:            true,
						Default:             booldefault.StaticBool(false),
						MarkdownDescription: "Put a line that is JSON under `json_field` as fields. Defaults to `false`.",
					},
					"json_field": schema.StringAttribute{
						Optional:            true,
						Computed:            true,
						Default:             stringdefault.StaticString("json"),
						MarkdownDescription: "The field for `parse_json`. Defaults to `json`.",
						Validators:          []validator.String{stringvalidator.RegexMatches(regexp.MustCompile(`\S`), "must not be blank")},
					},
				},
			},
			"credentials": schema.SingleNestedAttribute{
				Optional: true,
				MarkdownDescription: "How to sign in. Leave it out for a receiver without credentials. The API returns only `type`, so every other field is empty after an import until the next apply sets it from the configuration. " +
					"They are sent again with every change of the receiver itself, because the API asks for them when the destination, CA certificate or TLS server name changes.",
				Attributes: map[string]schema.Attribute{
					"type": schema.StringAttribute{
						Required:            true,
						MarkdownDescription: "`basic` with `username` and `password`, `api_key` with `api_key`, or `aws` with `access_key_id`, `secret_access_key`, `region` and `service`.",
						Validators:          []validator.String{stringvalidator.OneOf("basic", "api_key", "aws")},
					},
					"username":          schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "User name for `basic`."},
					"password":          schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Password for `basic`."},
					"api_key":           schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Key for `api_key`."},
					"access_key_id":     schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Access key ID for `aws`."},
					"secret_access_key": schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Secret access key for `aws`."},
					"region":            schema.StringAttribute{Optional: true, MarkdownDescription: "AWS region for `aws`."},
					"service": schema.StringAttribute{
						Optional:            true,
						MarkdownDescription: "`es` for OpenSearch Service or `aoss` for a Serverless search collection, for `aws`.",
						Validators:          []validator.String{stringvalidator.OneOf("es", "aoss")},
					},
				},
			},
			"ca_certificate": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "PEM certificates to trust when the receiver's own is not publicly trusted. No private key.",
				Validators:          notEmpty,
			},
			"tls_server_name": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Name to expect in the receiver's certificate when it differs from the host.",
				Validators:          notEmpty,
			},
			"projects": logSwitchAttribute("Project"),
			"apps":     logSwitchAttribute("App"),
			"services": logSwitchAttribute("Service"),
		},
	}
}

func (r *logReceiverResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = logReceiverSchema()
}

func (r *logReceiverResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, logReceiverSchema(), 0)
}

func (r *logReceiverResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(path.MatchRoot("endpoint"), path.MatchRoot("target_app_id")),
		resourcevalidator.RequiredTogether(path.MatchRoot("target_app_id"), path.MatchRoot("target_port"), path.MatchRoot("target_scheme")),
	}
}

func (r *logReceiverResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config logReceiverModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if knownString(config.Endpoint) {
		u, err := url.Parse(config.Endpoint.ValueString())
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			resp.Diagnostics.AddAttributeError(path.Root("endpoint"), "Invalid endpoint", "It must be an https URL without a user name, password, query string or fragment.")
		}
	}
	if strings.Contains(config.CACertificate.ValueString(), "PRIVATE KEY") {
		resp.Diagnostics.AddAttributeError(path.Root("ca_certificate"), "Invalid CA certificate", "It must hold PEM certificates and no private key.")
	}
	resp.Diagnostics.Append(validateLogCredentials(config.Credentials)...)
}

func validateLogCredentials(credentials types.Object) diag.Diagnostics {
	var diags diag.Diagnostics
	if credentials.IsNull() || credentials.IsUnknown() {
		return diags
	}
	kind := credentials.Attributes()["type"].(types.String).ValueString()
	fields, ok := logCredentialFields[kind]
	if !ok {
		return diags
	}
	for name, v := range credentials.Attributes() {
		value := v.(types.String)
		if name == "type" || value.IsUnknown() {
			continue
		}
		at := path.Root("credentials").AtName(name)
		switch needed := slices.Contains(fields, name); {
		case needed && strings.TrimSpace(value.ValueString()) == "":
			diags.AddAttributeError(at, "Missing credential", fmt.Sprintf("Credentials of type %s need %s.", kind, name))
		case !needed && !value.IsNull():
			diags.AddAttributeError(at, "Unexpected credential", fmt.Sprintf("Credentials of type %s do not use %s.", kind, name))
		}
	}
	return diags
}

func (m *logReceiverModel) switches() map[string]*types.Map {
	return map[string]*types.Map{"project": &m.Projects, "app": &m.Apps, "service": &m.Services}
}

func logSwitchPath(target logTarget) path.Path {
	return path.Root(target.level + "s").AtMapKey(target.uuid)
}

func (m *logReceiverModel) cells() map[logTarget]string {
	out := map[logTarget]string{}
	for level, values := range m.switches() {
		for uuid, value := range values.Elements() {
			if !value.IsNull() {
				out[logTarget{level, uuid}] = value.(types.String).ValueString()
			}
		}
	}
	return out
}

func (m *logReceiverModel) settingsRequest() *lyngbak.LogReceiverSettingsRequest {
	a := m.Settings.Attributes()
	return &lyngbak.LogReceiverSettingsRequest{
		Index:     stringPtr(a["index"].(types.String)),
		Mode:      stringPtr(a["mode"].(types.String)),
		Pipeline:  stringPtr(a["pipeline"].(types.String)),
		ParseJSON: boolPtr(a["parse_json"].(types.Bool)),
		JSONField: stringPtr(a["json_field"].(types.String)),
	}
}

func (m *logReceiverModel) credentialsRequest() *lyngbak.LogReceiverCredentialsRequest {
	if m.Credentials.IsNull() {
		return &lyngbak.LogReceiverCredentialsRequest{Type: "none"}
	}
	value := func(name string) string { return m.Credentials.Attributes()[name].(types.String).ValueString() }
	return &lyngbak.LogReceiverCredentialsRequest{
		Type:            value("type"),
		Username:        value("username"),
		Password:        value("password"),
		APIKey:          value("api_key"),
		AccessKeyID:     value("access_key_id"),
		SecretAccessKey: value("secret_access_key"),
		Region:          value("region"),
		Service:         value("service"),
	}
}

func (m *logReceiverModel) updateRequest() *lyngbak.UpdateLogReceiverRequest {
	return &lyngbak.UpdateLogReceiverRequest{
		Name:          stringPtr(m.Name),
		Enabled:       boolPtr(m.Enabled),
		DefaultOn:     boolPtr(m.DefaultOn),
		Sources:       lyngbak.Ptr(slices.Sorted(slices.Values(stringSetValues(m.Sources)))),
		Endpoint:      lyngbak.Ptr(m.Endpoint.ValueString()),
		TargetAppUUID: lyngbak.Ptr(m.TargetAppID.ValueString()),
		TargetPort:    lyngbak.Ptr(int(m.TargetPort.ValueInt64())),
		TargetScheme:  lyngbak.Ptr(m.TargetScheme.ValueString()),
		Settings:      m.settingsRequest(),
		Credentials:   m.credentialsRequest(),
		CACertificate: lyngbak.Ptr(m.CACertificate.ValueString()),
		TLSServerName: lyngbak.Ptr(m.TLSServerName.ValueString()),
	}
}

func logCredentialsFromAPI(known types.Object, got *lyngbak.LogReceiverCredentials) types.Object {
	if got.Type == "none" {
		return types.ObjectNull(logCredentialTypes)
	}
	if !known.IsNull() && known.Attributes()["type"].Equal(types.StringValue(got.Type)) {
		return known
	}
	values := map[string]attr.Value{}
	for name := range logCredentialTypes {
		values[name] = types.StringNull()
	}
	values["type"] = types.StringValue(got.Type)
	return types.ObjectValueMust(logCredentialTypes, values)
}

func (m *logReceiverModel) fill(got *lyngbak.LogReceiver) error {
	if got.Settings == nil || got.Credentials == nil {
		return fmt.Errorf("the API returned only the name of log receiver %s. The API token or its role is limited to some projects, and managing a log receiver needs access to every project of the workspace", got.UUID)
	}
	m.ID = types.StringValue(got.UUID)
	m.Name = types.StringValue(got.Name)
	m.Kind = types.StringValue(got.Kind)
	m.Enabled = types.BoolPointerValue(got.Enabled)
	m.DefaultOn = types.BoolPointerValue(got.DefaultOn)
	m.Sources = stringSetFromAPI(slices.Compact(slices.Sorted(slices.Values(got.Sources))))
	m.Endpoint = types.StringPointerValue(got.Endpoint)
	m.TargetAppID = types.StringPointerValue(got.TargetAppUUID)
	m.TargetPort = int64FromAPI(got.TargetPort)
	m.TargetScheme = types.StringPointerValue(got.TargetScheme)
	m.CACertificate = types.StringPointerValue(got.CACertificate)
	m.TLSServerName = types.StringPointerValue(got.TLSServerName)
	m.Settings = types.ObjectValueMust(logSettingTypes, map[string]attr.Value{
		"index":      types.StringValue(got.Settings.Index),
		"mode":       types.StringValue(got.Settings.Mode),
		"pipeline":   types.StringValue(got.Settings.Pipeline),
		"parse_json": types.BoolValue(got.Settings.ParseJSON),
		"json_field": types.StringValue(got.Settings.JSONField),
	})
	m.Credentials = logCredentialsFromAPI(m.Credentials, got.Credentials)
	return nil
}

func freeLogWarning(target logTarget, name, detail string) diag.Diagnostic {
	return diag.NewAttributeWarningDiagnostic(logSwitchPath(target), "Free tier logs are not sent",
		fmt.Sprintf("%s (%s) is on the free tier, whose logs are never sent to a log receiver. %s", name, target, detail))
}

func logSettingAfter(target logTarget, row lyngbak.LogRoutingRow, stored *string, plan, state map[logTarget]string, defaultOn bool) string {
	if target.level != "project" && row.ProjectUUID != nil {
		project := logTarget{"project", *row.ProjectUUID}
		if value, named := plan[project]; named {
			return value
		}
		if _, removed := state[project]; !removed && stored != nil && *stored != logInherit {
			return *stored
		}
	}
	if defaultOn {
		return logOn
	}
	return logOff
}

func logSettingGoesFirst(value, before, result, after string, newTarget bool) bool {
	switch value {
	case logOff:
		return true
	case logOn:
		return result == logOn && !newTarget
	}
	return before == logOn && (after == logOff || newTarget)
}

func (r *logReceiverResource) changedCells(ctx context.Context, planned, current *logReceiverModel) (first, last []lyngbak.LogRoutingSetting, diags diag.Diagnostics) {
	receiver, plan, state := current.ID.ValueString(), planned.cells(), current.cells()
	newTarget := !planned.TargetAppID.Equal(current.TargetAppID)
	changes := map[logTarget]string{}
	for target := range state {
		if _, kept := plan[target]; !kept {
			changes[target] = logInherit
		}
	}
	for target, value := range plan {
		if state[target] != value {
			changes[target] = value
		}
	}
	targets := make([]logTarget, 0, len(changes))
	for target := range changes {
		targets = append(targets, target)
	}
	rows, err := findLogRows(ctx, r.client, receiver, targets)
	if err != nil {
		diags.AddError("Unable to read log routing", explainLogError(err).Error())
		return nil, nil, diags
	}
	for _, target := range targets {
		value := changes[target]
		row, found := rows[target]
		cell := row.Cells[receiver]
		switch {
		case !found && value == logInherit:
		case !found:
			diags.AddAttributeError(logSwitchPath(target), "Not found", fmt.Sprintf("The workspace has no %s with logs of its own.", target))
		case row.Free && value == logOn:
			diags.Append(freeLogWarning(target, row.Name, "The setting is kept in state and written by the first apply after an upgrade."))
		case row.Free && value == logInherit:
			if !cell.Automatic && cell.Set != nil && *cell.Set == logOff {
				diags.Append(freeLogWarning(target, row.Name, "Its off cannot be removed now and is still set after an upgrade."))
			}
		default:
			var stored *string
			if row.ProjectUUID != nil {
				stored = rows[logTarget{"project", *row.ProjectUUID}].Cells[receiver].Set
			}
			after := logSettingAfter(target, row, stored, plan, state, planned.DefaultOn.ValueBool())
			setting := lyngbak.LogRoutingSetting{Level: target.level, UUID: target.uuid, Value: value}
			if logSettingGoesFirst(value, state[target], cell.Result, after, newTarget) {
				first = append(first, setting)
			} else {
				last = append(last, setting)
			}
		}
	}
	for _, settings := range [][]lyngbak.LogRoutingSetting{first, last} {
		slices.SortFunc(settings, func(a, b lyngbak.LogRoutingSetting) int {
			if a.Value == b.Value && (a.Level == "project") != (b.Level == "project") {
				if a.Level == "project" {
					return -1
				}
				return 1
			}
			return cmp.Or(-cmp.Compare(a.Value, b.Value), cmp.Compare(a.UUID, b.UUID))
		})
	}
	return first, last, diags
}

func (m *logReceiverModel) setCells(cells []lyngbak.LogRoutingSetting) {
	for level, values := range m.switches() {
		elements := values.Elements()
		changed := false
		for _, cell := range cells {
			if cell.Level != level {
				continue
			}
			changed = true
			if cell.Value == logInherit {
				delete(elements, cell.UUID)
			} else {
				elements[cell.UUID] = types.StringValue(cell.Value)
			}
		}
		if changed {
			*values = types.MapValueMust(types.StringType, elements)
		}
	}
}

func (r *logReceiverResource) writeCells(ctx context.Context, current *logReceiverModel, state *tfsdk.State, cells []lyngbak.LogRoutingSetting) diag.Diagnostics {
	var diags diag.Diagnostics
	for i := range cells {
		cells[i].Column = current.ID.ValueString()
	}
	for chunk := range slices.Chunk(cells, logPageSize) {
		if _, err := r.client.LogRouting.Update(ctx, &lyngbak.UpdateLogRoutingRequest{Cells: chunk}); err != nil {
			diags.AddError("Unable to set where the log receiver is on", explainLogError(err).Error())
			return diags
		}
		current.setCells(chunk)
		diags.Append(state.Set(ctx, current)...)
	}
	return diags
}

func (r *logReceiverResource) discard(ctx context.Context, id string, state *tfsdk.State) diag.Diagnostics {
	var diags diag.Diagnostics
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if err := r.client.LogReceivers.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		diags.AddError("Unable to delete the unfinished log receiver",
			fmt.Sprintf("Log receiver %s was created but not finished, and could not be deleted. The next apply replaces it. %s", id, explainLogError(err)))
		return diags
	}
	state.RemoveResource(ctx)
	return diags
}

func (r *logReceiverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan logReceiverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	offs, ons, diags := r.changedCells(ctx, &plan, &logReceiverModel{})
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	turnOnLast := plan.DefaultOn.ValueBool() && len(plan.cells()) > 0
	created, err := r.client.LogReceivers.Create(ctx, &lyngbak.CreateLogReceiverRequest{
		Name:          plan.Name.ValueString(),
		Kind:          plan.Kind.ValueString(),
		Enabled:       boolPtr(plan.Enabled),
		DefaultOn:     lyngbak.Ptr(plan.DefaultOn.ValueBool() && !turnOnLast),
		Sources:       lyngbak.Ptr(stringSetValues(plan.Sources)),
		Endpoint:      plan.Endpoint.ValueString(),
		TargetAppUUID: plan.TargetAppID.ValueString(),
		TargetPort:    int(plan.TargetPort.ValueInt64()),
		TargetScheme:  plan.TargetScheme.ValueString(),
		Settings:      plan.settingsRequest(),
		Credentials:   plan.credentialsRequest(),
		CACertificate: plan.CACertificate.ValueString(),
		TLSServerName: plan.TLSServerName.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create log receiver", explainLogError(err))...)
		return
	}
	current := plan
	for _, values := range current.switches() {
		*values = types.MapNull(types.StringType)
	}
	if err := current.fill(created); err != nil {
		resp.Diagnostics.AddError("Unable to create log receiver", err.Error())
		resp.Diagnostics.Append(r.discard(ctx, created.UUID, &resp.State)...)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &current)...)
	resp.Diagnostics.Append(r.writeCells(ctx, &current, &resp.State, append(offs, ons...))...)
	if !resp.Diagnostics.HasError() && turnOnLast {
		if _, err := r.client.LogReceivers.Update(ctx, created.UUID, &lyngbak.UpdateLogReceiverRequest{DefaultOn: lyngbak.Ptr(true)}); err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to turn on the log receiver for the workspace", explainLogError(err))...)
		}
	}
	if resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(r.discard(ctx, created.UUID, &resp.State)...)
		return
	}
	plan.ID = current.ID
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (m *logReceiverModel) refreshCells(rows map[logTarget]lyngbak.LogRoutingRow) diag.Diagnostics {
	var diags diag.Diagnostics
	for level, values := range m.switches() {
		if values.IsNull() {
			continue
		}
		kept := map[string]attr.Value{}
		for uuid, value := range values.Elements() {
			target := logTarget{level, uuid}
			row := rows[target]
			cell, found := row.Cells[m.ID.ValueString()]
			switch {
			case value.IsNull():
				kept[uuid] = value
			case !found:
			case row.Free:
				kept[uuid] = value
				if value.(types.String).ValueString() == logOn {
					diags.Append(freeLogWarning(target, row.Name, "The setting is written by the first apply after an upgrade."))
				}
			case !cell.Automatic && cell.Set != nil && *cell.Set != logInherit:
				kept[uuid] = types.StringValue(*cell.Set)
			}
		}
		*values = types.MapValueMust(types.StringType, kept)
	}
	return diags
}

func (r *logReceiverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state logReceiverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	got, err := r.client.LogReceivers.Get(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read log receiver", explainLogError(err))...)
		return
	}
	if err := state.fill(got); err != nil {
		resp.Diagnostics.AddError("Unable to read log receiver", err.Error())
		return
	}
	var targets []logTarget
	for target := range state.cells() {
		targets = append(targets, target)
	}
	rows, err := findLogRows(ctx, r.client, got.UUID, targets)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read log routing", explainLogError(err))...)
		return
	}
	resp.Diagnostics.Append(state.refreshCells(rows)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *logReceiverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state logReceiverModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	first, last, diags := r.changedCells(ctx, &plan, &state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	want := plan.updateRequest()
	if reflect.DeepEqual(want, state.updateRequest()) {
		first, last = append(first, last...), nil
		want = nil
	}
	resp.Diagnostics.Append(r.writeCells(ctx, &state, &resp.State, first)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if want != nil {
		updated, err := r.client.LogReceivers.Update(ctx, id, want)
		if err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to update log receiver", explainLogError(err))...)
			return
		}
		state.Credentials = plan.Credentials
		if err := state.fill(updated); err != nil {
			resp.Diagnostics.AddError("Unable to update log receiver", err.Error())
			return
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	}
	resp.Diagnostics.Append(r.writeCells(ctx, &state, &resp.State, last)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *logReceiverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state logReceiverModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.LogReceivers.Delete(ctx, state.ID.ValueString()); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete log receiver", explainLogError(err))...)
	}
}
