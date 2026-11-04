package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyngbak-cloud/lyngbak-go"
)

type base struct {
	client       *lyngbak.Client
	providerType string
	suffix       string
}

func (b *base) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = b.providerType + b.suffix
}

func (b *base) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *providerData, got %T", req.ProviderData))
		return
	}
	b.client = data.client
}

type dsBase struct {
	client       *lyngbak.Client
	providerType string
	suffix       string
}

func (b *dsBase) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = b.providerType + b.suffix
}

func (b *dsBase) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected *providerData, got %T", req.ProviderData))
		return
	}
	b.client = data.client
}

const importedKey = "imported"

func (b *base) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(markImported(ctx, resp)...)
}

func markImported(ctx context.Context, resp *resource.ImportStateResponse) diag.Diagnostics {
	return resp.Private.SetKey(ctx, importedKey, []byte("1"))
}

func takeImported(ctx context.Context, resp *resource.ReadResponse) (bool, diag.Diagnostics) {
	v, diags := resp.Private.GetKey(ctx, importedKey)
	if diags.HasError() || len(v) == 0 {
		return false, diags
	}
	diags.Append(resp.Private.SetKey(ctx, importedKey, nil)...)
	return true, diags
}

func diagFromError(summary string, err error) diag.Diagnostics {
	return paymentDiag(summary, err, true)
}

func diagFromUpdateError(summary string, err error) diag.Diagnostics {
	return paymentDiag(summary, err, false)
}

func paymentDiag(summary string, err error, creating bool) diag.Diagnostics {
	var d diag.Diagnostics
	var checkout *lyngbak.CheckoutRequiredError
	var pending *lyngbak.PaymentPendingError
	switch {
	case errors.As(err, &checkout) && creating:
		d.AddError(summary, fmt.Sprintf("%s. Complete the checkout at %s, then run terraform import with the new resource ID.", checkout.Message, checkout.CheckoutURL))
	case errors.As(err, &checkout):
		d.AddError(summary, fmt.Sprintf("%s. The change is waiting for the checkout at %s; it is applied once the payment is confirmed. Run terraform apply again afterwards.", checkout.Message, checkout.CheckoutURL))
	case errors.As(err, &pending) && creating:
		d.AddError(summary, fmt.Sprintf("%s (order %s). The resource appears once the payment is confirmed; add it with terraform import.", pending.Message, pending.OrderID))
	case errors.As(err, &pending):
		d.AddError(summary, fmt.Sprintf("%s (order %s). The change is waiting for payment and is applied once the payment is confirmed. Run terraform apply again afterwards.", pending.Message, pending.OrderID))
	default:
		d.AddError(summary, err.Error())
	}
	return d
}

func splitID(id string, n int) ([]string, error) {
	parts := strings.Split(id, "/")
	ok := len(parts) == n
	for _, p := range parts {
		if p == "" {
			ok = false
		}
	}
	if !ok {
		letters := make([]string, n)
		for i := range letters {
			letters[i] = string(rune('a' + i))
		}
		return nil, fmt.Errorf("expected import ID in the form %s", strings.Join(letters, "/"))
	}
	return parts, nil
}

func knownString(v types.String) bool {
	return !v.IsNull() && !v.IsUnknown()
}

func float64Ptr(v types.Float64) *float64 {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return lyngbak.Ptr(v.ValueFloat64())
}

func float64Changed(plan, state types.Float64) bool {
	if plan.IsNull() || plan.IsUnknown() {
		return false
	}
	return state.IsNull() || state.IsUnknown() || plan.ValueFloat64() != state.ValueFloat64()
}

func boolPtr(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	return lyngbak.Ptr(v.ValueBool())
}
