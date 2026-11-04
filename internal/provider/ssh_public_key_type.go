package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

var (
	_ basetypes.StringTypable                    = sshPublicKeyType{}
	_ basetypes.StringValuableWithSemanticEquals = sshPublicKeyValue{}
)

type sshPublicKeyType struct {
	basetypes.StringType
}

func (t sshPublicKeyType) Equal(o attr.Type) bool {
	other, ok := o.(sshPublicKeyType)
	return ok && t.StringType.Equal(other.StringType)
}

func (t sshPublicKeyType) String() string {
	return "sshPublicKeyType"
}

func (t sshPublicKeyType) ValueFromString(_ context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return sshPublicKeyValue{StringValue: in}, nil
}

func (t sshPublicKeyType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	attrValue, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	stringValue, ok := attrValue.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", attrValue)
	}
	return sshPublicKeyValue{StringValue: stringValue}, nil
}

func (t sshPublicKeyType) ValueType(context.Context) attr.Value {
	return sshPublicKeyValue{}
}

type sshPublicKeyValue struct {
	basetypes.StringValue
}

func newSSHPublicKeyValue(s string) sshPublicKeyValue {
	return sshPublicKeyValue{StringValue: basetypes.NewStringValue(s)}
}

func (v sshPublicKeyValue) Type(context.Context) attr.Type {
	return sshPublicKeyType{}
}

func (v sshPublicKeyValue) Equal(o attr.Value) bool {
	other, ok := o.(sshPublicKeyValue)
	return ok && v.StringValue.Equal(other.StringValue)
}

func sshKeyFields(s string) string {
	f := strings.Fields(s)
	if len(f) > 2 {
		f = f[:2]
	}
	return strings.Join(f, " ")
}

func (v sshPublicKeyValue) StringSemanticEquals(_ context.Context, o basetypes.StringValuable) (bool, diag.Diagnostics) {
	other, ok := o.(sshPublicKeyValue)
	if !ok {
		return false, nil
	}
	return sshKeyFields(v.ValueString()) == sshKeyFields(other.ValueString()), nil
}
