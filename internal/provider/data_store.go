package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/lyngbak-cloud/lyngbak-go"
)

type dataStoreModel struct {
	ID                  types.String   `tfsdk:"id"`
	Label               types.String   `tfsdk:"label"`
	RAMSize             types.Float64  `tfsdk:"ram_size"`
	DiskSize            types.Float64  `tfsdk:"disk_size"`
	CPUSize             types.Float64  `tfsdk:"cpu_size"`
	PublicAccess        types.Bool     `tfsdk:"public_access"`
	Instances           types.Int64    `tfsdk:"instances"`
	BackupEnabled       types.Bool     `tfsdk:"backup_enabled"`
	ScheduledBackup     types.String   `tfsdk:"scheduled_backup"`
	PostgresVersion     types.String   `tfsdk:"postgres_version"`
	MountPoint          types.String   `tfsdk:"mount_point"`
	StorageAccess       types.String   `tfsdk:"storage_access"`
	CreationMode        types.String   `tfsdk:"creation_mode"`
	ExternalHost        types.String   `tfsdk:"external_host"`
	ExternalPort        types.Int64    `tfsdk:"external_port"`
	AuthType            types.String   `tfsdk:"auth_type"`
	ReplicationUsername types.String   `tfsdk:"replication_username"`
	ReplicationPassword types.String   `tfsdk:"replication_password"`
	CACrt               types.String   `tfsdk:"ca_crt"`
	TLSCrt              types.String   `tfsdk:"tls_crt"`
	TLSKey              types.String   `tfsdk:"tls_key"`
	S3Enabled           types.Bool     `tfsdk:"s3_enabled"`
	S3Endpoint          types.String   `tfsdk:"s3_endpoint"`
	S3Bucket            types.String   `tfsdk:"s3_bucket"`
	S3Path              types.String   `tfsdk:"s3_path"`
	S3AccessKey         types.String   `tfsdk:"s3_access_key"`
	S3SecretKey         types.String   `tfsdk:"s3_secret_key"`
	S3ServerName        types.String   `tfsdk:"s3_server_name"`
	ConnectionDetails   types.Map      `tfsdk:"connection_details"`
	Name                types.String   `tfsdk:"name"`
	State               types.String   `tfsdk:"state"`
	Timeouts            timeouts.Value `tfsdk:"timeouts"`
}

var (
	externalReplicaAttrs = []string{"external_host", "external_port", "auth_type", "replication_username", "replication_password", "ca_crt", "tls_crt", "tls_key", "s3_enabled", "s3_endpoint", "s3_bucket", "s3_path", "s3_access_key", "s3_secret_key", "s3_server_name"}
	s3Attrs              = []string{"s3_endpoint", "s3_bucket", "s3_path", "s3_access_key", "s3_secret_key", "s3_server_name"}
)

func computedString(desc string, v ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Computed: true, MarkdownDescription: desc, Validators: v,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func replaceComputedString(desc string, v ...validator.String) schema.StringAttribute {
	a := computedString(desc, v...)
	a.PlanModifiers = append(a.PlanModifiers, stringplanmodifier.RequiresReplace())
	return a
}

const writeOnlyNote = " Write-only: the API does not return it, so it is kept from the configuration and is empty after import. Changing it replaces the object, except when the prior value is empty (after import)."

const writeOnlyReplaceDesc = "Replaces the object when the value changes, unless the prior value is empty."

func writeOnlyReplaceString() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = !req.StateValue.IsNull()
	}, writeOnlyReplaceDesc, writeOnlyReplaceDesc)
}

func writeOnlyReplaceInt64() planmodifier.Int64 {
	return int64planmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.Int64Request, resp *int64planmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = !req.StateValue.IsNull()
	}, writeOnlyReplaceDesc, writeOnlyReplaceDesc)
}

func writeOnlyReplaceBool() planmodifier.Bool {
	return boolplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.BoolRequest, resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
		resp.RequiresReplace = !req.StateValue.IsNull()
	}, writeOnlyReplaceDesc, writeOnlyReplaceDesc)
}

func writeOnlyString(desc string, sensitive bool, v ...validator.String) schema.StringAttribute {
	return schema.StringAttribute{
		Optional: true, Sensitive: sensitive, Validators: v,
		MarkdownDescription: desc + writeOnlyNote,
		PlanModifiers:       []planmodifier.String{writeOnlyReplaceString()},
	}
}

func dataStoreAttributes(noun string) map[string]schema.Attribute {
	replica := "Used with `creation_mode = \"external_replica\"`."
	return map[string]schema.Attribute{
		"label": schema.StringAttribute{
			Required:            true,
			MarkdownDescription: "Display name. Changing it updates the " + noun + " in place.",
			Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
		},
		"ram_size": schema.Float64Attribute{
			Optional: true, Computed: true,
			MarkdownDescription: "RAM, in MiB. Changing it updates the " + noun + " in place. Not supported for storage.",
			PlanModifiers:       []planmodifier.Float64{float64planmodifier.UseStateForUnknown()},
		},
		"disk_size": schema.Float64Attribute{
			Optional: true, Computed: true,
			MarkdownDescription: "Disk, in GiB. Changing it updates the " + noun + " in place; the API refuses to shrink a database disk.",
			PlanModifiers:       []planmodifier.Float64{float64planmodifier.UseStateForUnknown()},
		},
		"cpu_size": schema.Float64Attribute{
			Optional: true, Computed: true,
			MarkdownDescription: "CPU, in cores. Changing it updates the " + noun + " in place. On a free plan the API stores 0.1 at creation whatever is sent; the configured value is then kept in state. Not supported for storage.",
			PlanModifiers:       []planmodifier.Float64{float64planmodifier.UseStateForUnknown()},
		},
		"public_access": schema.BoolAttribute{
			Optional: true, Computed: true,
			MarkdownDescription: "Expose the database on the public internet. Changing it updates the " + noun + " in place. Not supported for storage; always `true` for an external replica.",
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"instances": schema.Int64Attribute{
			Optional: true, Computed: true,
			MarkdownDescription: "Number of PostgreSQL instances: `1` for standalone, `3`, `5` or `7` for an HA cluster. Changing it updates the " + noun + " in place. PostgreSQL only.",
			Validators:          []validator.Int64{int64validator.OneOf(1, 3, 5, 7)},
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
		},
		"backup_enabled": schema.BoolAttribute{
			Optional: true, Computed: true,
			MarkdownDescription: "Automatic backups. The API reports the effective value: `false` on a free plan, otherwise `true` unless disabled. A configured `true` is kept in state on a free plan. Changing it updates the " + noun + " in place. PostgreSQL only.",
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
		},
		"scheduled_backup": computedString("Backup schedule as a 6-field cron expression (second minute hour day month weekday). Defaults to `0 0 3 * * *`. Changing it updates the "+noun+" in place. PostgreSQL only.",
			stringvalidator.LengthAtLeast(1)),
		"postgres_version": replaceComputedString("PostgreSQL major version, for example `16`. Changing it replaces the " + noun + "."),
		"mount_point":      replaceComputedString("Container mount path, for example `/data`. Changing it replaces the " + noun + ". Storage only."),
		"storage_access":   replaceComputedString("Storage access mode: `RWO` (single node) or `RWX` (multi-node). Changing it replaces the "+noun+". Storage only.", stringvalidator.OneOf("RWO", "RWX")),
		"creation_mode": schema.StringAttribute{
			Optional: true, Computed: true,
			MarkdownDescription: "`fresh` (a new database, the default) or `external_replica` (a streaming replica of an external PostgreSQL server). Changing it replaces the " + noun + ".",
			Default:             stringdefault.StaticString("fresh"),
			Validators:          []validator.String{stringvalidator.OneOf("fresh", "external_replica")},
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"external_host": writeOnlyString("Hostname of the external PostgreSQL source. Required for an external replica. "+replica, false),
		"external_port": schema.Int64Attribute{
			Optional:            true,
			MarkdownDescription: "Port of the external PostgreSQL source. Required for an external replica. " + replica + writeOnlyNote,
			PlanModifiers:       []planmodifier.Int64{writeOnlyReplaceInt64()},
		},
		"auth_type":            writeOnlyString("Replication authentication: `password` (the default) or `tls`. "+replica, false, stringvalidator.OneOf("password", "tls")),
		"replication_username": writeOnlyString("Replication user. Required for password authentication. "+replica, false),
		"replication_password": writeOnlyString("Replication password. Required for password authentication. "+replica, true),
		"ca_crt":               writeOnlyString("CA certificate. Required for TLS authentication. "+replica, true),
		"tls_crt":              writeOnlyString("TLS client certificate. Required for TLS authentication. "+replica, true),
		"tls_key":              writeOnlyString("TLS client key. Required for TLS authentication. "+replica, true),
		"s3_enabled": schema.BoolAttribute{
			Optional:            true,
			MarkdownDescription: "Enable the S3 WAL archive fallback; all `s3_*` attributes are then required. " + replica + writeOnlyNote,
			PlanModifiers:       []planmodifier.Bool{writeOnlyReplaceBool()},
		},
		"s3_endpoint":    writeOnlyString("S3 endpoint URL of the WAL archive. "+replica, false),
		"s3_bucket":      writeOnlyString("S3 bucket of the WAL archive. "+replica, false),
		"s3_path":        writeOnlyString("S3 path prefix of the WAL archive. "+replica, false),
		"s3_server_name": writeOnlyString("Archive server name used by `barman-cloud-wal-archive`. "+replica, false),
		"s3_access_key":  writeOnlyString("S3 access key of the WAL archive. "+replica, true),
		"s3_secret_key":  writeOnlyString("S3 secret key of the WAL archive. "+replica, true),
		"connection_details": schema.MapAttribute{
			Computed: true, Sensitive: true, ElementType: types.StringType,
			MarkdownDescription: "Connection details, flattened into keys joined with `.`, for example `internal.hostname`, `internal.port`, `internal.username`, `internal.password`, `internal.database`, `internal.connection_url` and, with public access, `external.external_connection_url` (plus `external.psql_command` for PostgreSQL). Empty for storage.",
			PlanModifiers:       []planmodifier.Map{mapplanmodifier.UseStateForUnknown()},
		},
		"name": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "Name assigned by the API.",
			PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
		},
		"state": schema.StringAttribute{
			Computed:            true,
			MarkdownDescription: "State, for example `pending`, `processing`, `running`, `healthy` (databases) or `bound` (storage).",
		},
	}
}

func dataStoreBlocks() map[string]schema.Block {
	return map[string]schema.Block{
		"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
	}
}

func stateReady(s types.String) bool {
	ok, _ := dataStoreReady("", "", s.ValueString())
	return ok
}

func knownChanged(plan, state attr.Value) bool {
	return !plan.IsNull() && !plan.IsUnknown() && !plan.Equal(state)
}

func (p dataStoreModel) updateRequest(s dataStoreModel) (lyngbak.UpdateAppAddonRequest, bool) {
	var u lyngbak.UpdateAppAddonRequest
	changed := false
	if knownChanged(p.Label, s.Label) {
		u.Label, changed = p.Label.ValueString(), true
	}
	if float64Changed(p.RAMSize, s.RAMSize) {
		u.RAMSize, changed = float64Ptr(p.RAMSize), true
	}
	if float64Changed(p.DiskSize, s.DiskSize) {
		u.DiskSize, changed = float64Ptr(p.DiskSize), true
	}
	if float64Changed(p.CPUSize, s.CPUSize) {
		u.CPUSize, changed = float64Ptr(p.CPUSize), true
	}
	if knownChanged(p.PublicAccess, s.PublicAccess) {
		u.PublicAccess, changed = boolString(p.PublicAccess), true
	}
	if knownChanged(p.BackupEnabled, s.BackupEnabled) {
		u.BackupEnabled, changed = boolString(p.BackupEnabled), true
	}
	if knownChanged(p.ScheduledBackup, s.ScheduledBackup) {
		u.ScheduledBackup, changed = p.ScheduledBackup.ValueString(), true
	}
	if knownChanged(p.Instances, s.Instances) {
		u.Instances, changed = int64Ptr(p.Instances), true
	}
	return u, changed
}

func connectionDetailsValue(ctx context.Context, in map[string]any) (types.Map, diag.Diagnostics) {
	return types.MapValueFrom(ctx, types.StringType, flattenConnectionDetails(in))
}

func stringOrNull(v *string) types.String {
	if v == nil || *v == "" {
		return types.StringNull()
	}
	return types.StringValue(*v)
}

func planConnectionDetails(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state types.Bool
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("public_access"), &plan)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("public_access"), &state)...)
	if plan.IsUnknown() || knownChanged(plan, state) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("connection_details"), types.MapUnknown(types.StringType))...)
	}
}

func waitDataStore(ctx context.Context, timeout time.Duration, kind, id string, state func(context.Context) (string, error)) error {
	return waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		s, err := state(ctx)
		if err != nil {
			return false, err
		}
		return dataStoreReady(kind, id, s)
	})
}

type dataStoreConfig map[string]tftypes.Value

func newDataStoreConfig(cfg tfsdk.Config) dataStoreConfig {
	var m map[string]tftypes.Value
	_ = cfg.Raw.As(&m)
	return m
}

func (c dataStoreConfig) set(name string) bool {
	v, ok := c[name]
	return ok && !v.IsNull()
}

func (c dataStoreConfig) str(name string) (string, bool) {
	v, ok := c[name]
	if !ok || !v.IsKnown() || v.IsNull() {
		return "", false
	}
	var s string
	if err := v.As(&s); err != nil {
		return "", false
	}
	return s, true
}

func (c dataStoreConfig) boolean(name string) (val, known bool) {
	v, ok := c[name]
	if !ok || !v.IsKnown() || v.IsNull() {
		return false, false
	}
	if err := v.As(&val); err != nil {
		return false, false
	}
	return val, true
}

func validateDataStore(cfg tfsdk.Config, noun, kindAttr string, unsupported map[string][]string) diag.Diagnostics {
	var diags diag.Diagnostics
	c := newDataStoreConfig(cfg)
	kind, kindKnown := c.str(kindAttr)
	if kindKnown {
		for _, n := range unsupported[kind] {
			if c.set(n) {
				diags.AddAttributeError(path.Root(n), "Unsupported attribute", fmt.Sprintf("`%s` is not supported for a %s %s: the API ignores it.", n, kind, noun))
			}
		}
	}
	mode, modeKnown := c.str("creation_mode")
	if !c.set("creation_mode") {
		mode, modeKnown = "fresh", true
	}
	if !modeKnown {
		return diags
	}
	if mode != "external_replica" {
		for _, n := range externalReplicaAttrs {
			if c.set(n) {
				diags.AddAttributeError(path.Root(n), "Unsupported attribute", fmt.Sprintf("`%s` is only used when `creation_mode` is `external_replica`.", n))
			}
		}
		return diags
	}
	if kindKnown && kind != "postgres" {
		diags.AddAttributeError(path.Root("creation_mode"), "Unsupported creation mode", fmt.Sprintf("`creation_mode` `external_replica` is only supported for postgres, not %s.", kind))
	}
	required := func(names ...string) {
		for _, n := range names {
			if !c.set(n) {
				diags.AddAttributeError(path.Root(n), "Missing attribute", fmt.Sprintf("`%s` is required for an external replica.", n))
			}
		}
	}
	required("external_host", "external_port")
	auth, authKnown := c.str("auth_type")
	if !c.set("auth_type") {
		auth, authKnown = "password", true
	}
	switch {
	case authKnown && auth == "tls":
		required("ca_crt", "tls_crt", "tls_key")
	case authKnown:
		required("replication_username", "replication_password")
	}
	if pa, ok := c.boolean("public_access"); ok && !pa {
		diags.AddAttributeError(path.Root("public_access"), "Invalid attribute", "An external replica is always created with public access; `public_access` cannot be `false`.")
	}
	s3, s3Known := c.boolean("s3_enabled")
	if !c.set("s3_enabled") {
		s3Known = true
	}
	switch {
	case s3Known && s3:
		required(s3Attrs...)
	case s3Known:
		for _, n := range s3Attrs {
			if c.set(n) {
				diags.AddAttributeError(path.Root(n), "Unsupported attribute", fmt.Sprintf("`%s` is only used when `s3_enabled` is `true`.", n))
			}
		}
	}
	return diags
}
