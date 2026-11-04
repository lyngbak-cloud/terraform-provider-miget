package provider_test

import (
	"testing"

	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestUnitSelectSweepVPCs(t *testing.T) {
	in := []lyngbak.VPC{
		{UUID: "a", Name: "tfacc-abc123"},
		{UUID: "b", Name: "smoke-abc123"},
		{UUID: "c", Name: "prod-tfacc-x"},
		{UUID: "d", Name: "tfacc-"},
		{UUID: "e", Name: "other"},
	}
	got := selectSweepVPCs(in)
	if len(got) != 2 || got[0].UUID != "a" || got[1].UUID != "d" {
		t.Fatalf("unexpected selection: %+v", got)
	}
	if len(selectSweepVPCs(nil)) != 0 {
		t.Fatal("expected empty selection")
	}
}
