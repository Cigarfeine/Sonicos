package downloader

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestExtractUnsupportedURL(t *testing.T) {
	d := NewDownloader(5 * time.Second)
	defer d.Close()
	_, err := d.Extract(context.Background(), "https://example.com/not-media")
	if err == nil || !strings.Contains(err.Error(), "unsupported URL") {
		t.Fatalf("expected unsupported URL error, got %v", err)
	}
}

func TestSupportedServices(t *testing.T) {
	d := NewDownloader(5 * time.Second)
	defer d.Close()
	services := d.GetSupportedServices()
	want := map[string]bool{
		"youtube": false, "instagram": false, "tiktok": false, "twitter": false,
		"reddit": false, "vimeo": false, "soundcloud": false, "pinterest": false,
		"facebook": false, "twitch": false,
	}
	for _, name := range services {
		if _, ok := want[name]; ok {
			want[name] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("expected service %q to be registered", name)
		}
	}
}

func TestEmptyURL(t *testing.T) {
	d := NewDownloader(5 * time.Second)
	defer d.Close()
	if _, err := d.Extract(context.Background(), "  "); err == nil {
		t.Fatal("expected error for empty URL")
	}
}
