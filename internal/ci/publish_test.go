package ci

import (
	"os"
	"slices"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestPublishPushOnlyAcceptsVersionTags(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/publish.yml")
	if err != nil {
		t.Fatal(err)
	}
	var publish struct {
		On struct {
			Push struct {
				Branches       []string
				BranchesIgnore []string `yaml:"branches-ignore"`
				Tags           []string
			}
		}
	}
	if err := yaml.Unmarshal(data, &publish); err != nil {
		t.Fatal(err)
	}
	push := publish.On.Push
	// Any branch filter opts pushes to branches back in. A tag-only filter opts them out.
	if len(push.Branches) != 0 || len(push.BranchesIgnore) != 0 || len(push.Tags) == 0 {
		t.Fatal("publish can start on a branch push without waiting for CI")
	}
	if !slices.Equal(push.Tags, []string{"v*"}) {
		t.Errorf("direct publish tag filters = %q, want only v*", push.Tags)
	}
}
