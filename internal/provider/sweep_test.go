package provider_test

import (
	"slices"
	"testing"

	"github.com/lyngbak-cloud/lyngbak-go"
)

func TestForeignChild(t *testing.T) {
	children := []sweepChild{
		{owner: "p1", name: "tfacc-a", test: true},
		{owner: "p2", name: "prod-app", test: false},
		{owner: "p2", name: "tfacc-b", test: true},
	}
	if name, held := foreignChild("p1", children); held {
		t.Fatalf("p1 blocked by %s", name)
	}
	if name, held := foreignChild("p2", children); !held || name != "prod-app" {
		t.Fatalf("p2: held=%v name=%q", held, name)
	}
	if _, held := foreignChild("p3", children); held {
		t.Fatal("p3 blocked")
	}
	if _, held := foreignChild("p1", nil); held {
		t.Fatal("nil children blocked")
	}
}

func TestIsSweepName(t *testing.T) {
	if !isSweepName("x", "tfacc-1") || isSweepName("x", "other") || isSweepName() {
		t.Fatal("isSweepName")
	}
}

func TestSweepChildrenIncludeStacks(t *testing.T) {
	project, resourceID := "p1", "r1"
	stacks := []lyngbak.Stack{
		{UUID: "s1", Label: "prod-stack", ProjectID: &project, Miget: &lyngbak.Resource{UUID: resourceID}},
		{UUID: "s2", Label: "tfacc-stack", ProjectID: &project, Miget: &lyngbak.Resource{UUID: resourceID}},
		{UUID: "s3", Label: "loose"},
	}
	byProject, byResource := sweepChildren(nil, nil, nil, nil, stacks)
	if name, held := foreignChild("p1", byProject); !held || name != "prod-stack" {
		t.Fatalf("project: held=%v name=%q", held, name)
	}
	if name, held := foreignChild("r1", byResource); !held || name != "prod-stack" {
		t.Fatalf("resource: held=%v name=%q", held, name)
	}
	if !slices.Contains(byProject, sweepChild{"p1", "tfacc-stack", true}) || !slices.Contains(byResource, sweepChild{"r1", "tfacc-stack", true}) {
		t.Fatalf("test stack missing: %v %v", byProject, byResource)
	}
	if len(byProject) != 2 || len(byResource) != 2 {
		t.Fatalf("stack without project or resource listed: %v %v", byProject, byResource)
	}
}
