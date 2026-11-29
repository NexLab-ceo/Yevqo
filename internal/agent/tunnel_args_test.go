package agent

import (
	"reflect"
	"testing"
)

func TestCloudflaredRunArgsFlagOrder(t *testing.T) {
	got := cloudflaredRunArgs("/data/cloudflared/site.token")
	want := []string{"tunnel", "--no-autoupdate", "run", "--token-file", "/data/cloudflared/site.token"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cloudflaredRunArgs() = %#v, want %#v", got, want)
	}
}
