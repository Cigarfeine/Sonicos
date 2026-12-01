package plugins

import (
	"os"
	"testing"
)

func TestPotProviderArgs(t *testing.T) {
	os.Unsetenv("BGUTIL_POT_HOME")
	if got := potProviderArgs(); got != nil {
		t.Fatalf("expected nil when unset, got %v", got)
	}

	os.Setenv("BGUTIL_POT_HOME", "/opt/bgutil/server")
	defer os.Unsetenv("BGUTIL_POT_HOME")
	got := potProviderArgs()
	if len(got) != 2 || got[0] != "--extractor-args" {
		t.Fatalf("unexpected args: %v", got)
	}
	if got[1] != "youtubepot-bgutilscript:server_home=/opt/bgutil/server" {
		t.Fatalf("unexpected extractor arg: %s", got[1])
	}
}
