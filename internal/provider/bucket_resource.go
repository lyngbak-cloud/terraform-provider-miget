package provider

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

var (
	_ resource.ResourceWithConfigure   = &bucketResource{}
	_ resource.ResourceWithImportState = &bucketResource{}
	_ resource.ResourceWithMoveState   = &bucketResource{}
	_ resource.ResourceWithModifyPlan  = &bucketResource{}
)

const bucketGiB = 1 << 30

type bucketResource struct {
	base
}

func newBucketResource(providerType string) resource.Resource {
	return &bucketResource{base{providerType: providerType, suffix: "_bucket"}}
}

type bucketModel struct {
	ID             types.String         `tfsdk:"id"`
	Label          types.String         `tfsdk:"label"`
	ResourceID     types.String         `tfsdk:"resource_id"`
	ProjectID      types.String         `tfsdk:"project_id"`
	Visibility     types.String         `tfsdk:"visibility"`
	DiskSize       types.Float64        `tfsdk:"disk_size"`
	Policy         jsontypes.Normalized `tfsdk:"policy"`
	ACL            types.String         `tfsdk:"acl"`
	Name           types.String         `tfsdk:"name"`
	State          types.String         `tfsdk:"state"`
	S3Endpoint     types.String         `tfsdk:"s3_endpoint"`
	PublicEndpoint types.String         `tfsdk:"public_endpoint"`
	RegionCode     types.String         `tfsdk:"region_code"`
	S3AccessKey    types.String         `tfsdk:"s3_access_key"`
	S3SecretKey    types.String         `tfsdk:"s3_secret_key"`
	Timeouts       timeouts.Value       `tfsdk:"timeouts"`
}

func stableComputed(desc string) schema.StringAttribute {
	return schema.StringAttribute{
		Computed:            true,
		MarkdownDescription: desc,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func bucketSchema() schema.Schema {
	secret := func(desc string) schema.StringAttribute {
		a := stableComputed(desc)
		a.Sensitive = true
		return a
	}
	return schema.Schema{
		MarkdownDescription: "Manages a Miget S3-compatible object storage bucket.",
		Attributes: map[string]schema.Attribute{
			"id": stableComputed("Bucket UUID."),
			"label": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Bucket label (display name).",
			},
			"resource_id": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "UUID of the compute resource the bucket is attached to. Changing it replaces the bucket.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"project_id": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "UUID of the project the bucket is assigned to. When omitted the bucket is created without a project and the assignment is not managed afterwards. Changing it moves the bucket in place.",
			},
			"visibility": schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("private_access"),
				MarkdownDescription: "Bucket visibility: `private_access` or `public_access`. Defaults to `private_access`.",
				Validators:          []validator.String{stringvalidator.OneOf("private_access", "public_access")},
			},
			"disk_size": schema.Float64Attribute{
				Optional:            true,
				Computed:            true,
				MarkdownDescription: "Disk allocation in GiB. When omitted the API allocates `0.1` and the value is not managed afterwards. It can be changed in place but not below the space already used.",
				PlanModifiers:       []planmodifier.Float64{float64planmodifier.UseStateForUnknown()},
			},
			"policy": schema.StringAttribute{
				Optional:            true,
				CustomType:          jsontypes.NormalizedType{},
				MarkdownDescription: "S3-compatible bucket policy as a JSON document. Whitespace and key order differences are ignored. Removing it deletes the policy. When omitted the policy is not managed.",
			},
			"acl": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "S3-compatible access control list as an XML document. Removing it deletes the ACL. When omitted the ACL is not managed.",
			},
			"name":            stableComputed("Bucket name assigned by the API. It is the S3 bucket name."),
			"state":           schema.StringAttribute{Computed: true, MarkdownDescription: "Bucket state: `pending`, `active`, `blocked` or `failed`."},
			"s3_endpoint":     stableComputed("S3 endpoint URL."),
			"public_endpoint": schema.StringAttribute{Computed: true, MarkdownDescription: "Public URL of the bucket. Set only when `visibility` is `public_access`."},
			"region_code":     stableComputed("Region code of the compute resource."),
			"s3_access_key":   secret("S3 access key."),
			"s3_secret_key":   secret("S3 secret key."),
		},
		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(context.Background(), timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

func (r *bucketResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = bucketSchema()
}

func (r *bucketResource) MoveState(context.Context) []resource.StateMover {
	return moveFromTwin(r.providerType, r.suffix, bucketSchema(), 0)
}

func (r *bucketResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, state bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var configured types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("project_id"), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.ProjectID.IsUnknown() && configured.IsNull() {
		plan.ProjectID = state.ProjectID
		resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
	}
}

func diskSizeFromQuota(prior types.Float64, quotaBytes int64) types.Float64 {
	if !prior.IsNull() && !prior.IsUnknown() {
		if math.Abs(float64(int64(prior.ValueFloat64()*bucketGiB))-float64(quotaBytes)) <= 1 {
			return prior
		}
	}
	return types.Float64Value(math.Round(float64(quotaBytes)/bucketGiB*1e6) / 1e6)
}

func (m *bucketModel) fill(ctx context.Context, b *lyngbak.Bucket, imported bool) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(b.UUID)
	m.Label = types.StringValue(b.Label)
	m.ResourceID = types.StringValue(b.ResourceID)
	m.ProjectID = types.StringPointerValue(b.ProjectID)
	m.Visibility = types.StringValue(b.Visibility)
	m.DiskSize = diskSizeFromQuota(m.DiskSize, b.QuotaBytes)
	m.Name = types.StringValue(b.Name)
	m.State = types.StringValue(b.State)
	m.S3Endpoint = types.StringValue(b.S3Endpoint)
	m.PublicEndpoint = stringOrNull(&b.PublicEndpoint)
	m.RegionCode = types.StringValue(b.RegionCode)
	m.S3AccessKey = types.StringValue(b.S3AccessKey)
	m.S3SecretKey = types.StringValue(b.S3SecretKey)
	managed := imported || !m.Policy.IsNull()
	switch {
	case !managed || b.Policy == "":
		m.Policy = jsontypes.NewNormalizedNull()
	default:
		next := jsontypes.NewNormalizedValue(b.Policy)
		if !m.Policy.IsNull() && !m.Policy.IsUnknown() {
			eq, d := m.Policy.StringSemanticEquals(ctx, next)
			diags.Append(d...)
			if eq {
				next = m.Policy
			}
		}
		m.Policy = next
	}
	if (imported || !m.ACL.IsNull()) && b.ACL != "" {
		m.ACL = types.StringValue(b.ACL)
	} else {
		m.ACL = types.StringNull()
	}
	return diags
}

func (r *bucketResource) waitActive(ctx context.Context, timeout time.Duration, id string) error {
	return waitFor(ctx, timeout, func(ctx context.Context) (bool, error) {
		b, err := r.client.Buckets.Get(ctx, id)
		if err != nil {
			return false, err
		}
		switch b.State {
		case "active":
			return true, nil
		case "failed", "blocked":
			return false, fmt.Errorf("bucket %s entered state %q", id, b.State)
		}
		return false, nil
	})
}

func (r *bucketResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Create(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	created, err := r.client.Buckets.Create(ctx, &lyngbak.CreateBucketRequest{
		Label:      plan.Label.ValueString(),
		ResourceID: plan.ResourceID.ValueString(),
		ProjectID:  plan.ProjectID.ValueString(),
		Visibility: plan.Visibility.ValueString(),
		DiskSize:   float64Ptr(plan.DiskSize),
	})
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to create bucket", err)...)
		return
	}
	saved := plan
	saved.Policy, saved.ACL = jsontypes.NewNormalizedNull(), types.StringNull()
	resp.Diagnostics.Append(saved.fill(ctx, created, false)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &saved)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.waitActive(ctx, timeout, created.UUID); err != nil {
		resp.Diagnostics.AddError("Bucket did not become active", err.Error())
		return
	}
	if knownString(plan.Policy.StringValue) {
		if _, err := r.client.Buckets.UpdatePolicy(ctx, created.UUID, plan.Policy.ValueString()); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to set bucket policy", err)...)
			return
		}
	}
	if knownString(plan.ACL) {
		if _, err := r.client.Buckets.UpdateACL(ctx, created.UUID, plan.ACL.ValueString()); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to set bucket ACL", err)...)
			return
		}
	}
	final, err := r.client.Buckets.Get(ctx, created.UUID)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read bucket", err)...)
		return
	}
	resp.Diagnostics.Append(plan.fill(ctx, final, false)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	b, err := r.client.Buckets.Get(ctx, state.ID.ValueString())
	if lyngbak.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read bucket", err)...)
		return
	}
	imported, diags := takeImported(ctx, resp)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(state.fill(ctx, b, imported)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *bucketResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state bucketModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := plan.Timeouts.Update(ctx, 20*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := state.ID.ValueString()
	body := lyngbak.UpdateBucketRequest{}
	changed := false
	if !plan.Label.Equal(state.Label) {
		body.Label, changed = plan.Label.ValueString(), true
	}
	if knownChanged(plan.ProjectID, state.ProjectID) {
		body.ProjectID, changed = plan.ProjectID.ValueString(), true
	}
	if knownChanged(plan.Visibility, state.Visibility) {
		body.Visibility, changed = plan.Visibility.ValueString(), true
	}
	if float64Changed(plan.DiskSize, state.DiskSize) {
		body.DiskSize, changed = float64Ptr(plan.DiskSize), true
	}
	if changed {
		if _, err := r.client.Buckets.Update(ctx, id, &body); err != nil {
			resp.Diagnostics.Append(diagFromUpdateError("Unable to update bucket", err)...)
			return
		}
		if err := r.waitActive(ctx, timeout, id); err != nil {
			resp.Diagnostics.AddError("Bucket did not become active", err.Error())
			return
		}
	}
	if plan.Policy.IsNull() {
		if !state.Policy.IsNull() {
			if err := r.client.Buckets.DeletePolicy(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
				resp.Diagnostics.Append(diagFromError("Unable to delete bucket policy", err)...)
				return
			}
		}
	} else if eq, d := plan.Policy.StringSemanticEquals(ctx, state.Policy); d.HasError() || !eq {
		if _, err := r.client.Buckets.UpdatePolicy(ctx, id, plan.Policy.ValueString()); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to set bucket policy", err)...)
			return
		}
	}
	if plan.ACL.IsNull() {
		if !state.ACL.IsNull() {
			if err := r.client.Buckets.DeleteACL(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
				resp.Diagnostics.Append(diagFromError("Unable to delete bucket ACL", err)...)
				return
			}
		}
	} else if !plan.ACL.Equal(state.ACL) {
		if _, err := r.client.Buckets.UpdateACL(ctx, id, plan.ACL.ValueString()); err != nil {
			resp.Diagnostics.Append(diagFromError("Unable to set bucket ACL", err)...)
			return
		}
	}
	final, err := r.client.Buckets.Get(ctx, id)
	if err != nil {
		resp.Diagnostics.Append(diagFromError("Unable to read bucket", err)...)
		return
	}
	resp.Diagnostics.Append(plan.fill(ctx, final, false)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *bucketResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state bucketModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	timeout, diags := state.Timeouts.Delete(ctx, 10*time.Minute)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	if err := r.client.Buckets.Delete(ctx, id); err != nil && !lyngbak.IsNotFound(err) {
		resp.Diagnostics.Append(diagFromError("Unable to delete bucket", err)...)
		return
	}
	err := waitGone(ctx, timeout, func(ctx context.Context) error {
		_, err := r.client.Buckets.Get(ctx, id)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Bucket was not deleted", err.Error())
	}
}
