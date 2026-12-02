package catalog_test

import (
	"context"
	"testing"
	"time"

	"piwinshrink/internal/catalog"
)

func TestFetchOfficialRaspberryPiCatalog(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	items, err := catalog.FetchImages(ctx)
	if err != nil {
		t.Fatalf("FetchImages failed: %v", err)
	}
	if len(items) < 5 {
		t.Fatalf("expected at least 5 OS images from official catalog, got %d", len(items))
	}
	t.Logf("Fetched %d official Raspberry Pi OS catalog images; top entry: %s (%s, %s)",
		len(items), items[0].Name, items[0].InitFormat, items[0].ReleaseDate)
}
