package tiles

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func makeTestPNG(c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestCachePrefetchAndOfflineReuse(t *testing.T) {
	var hits atomic.Int32
	tileBytes := makeTestPNG(color.RGBA{R: 100, G: 180, B: 220, A: 255})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(tileBytes)
	}))
	defer srv.Close()

	dir := t.TempDir()
	cache, err := NewCache(Options{
		RootDir:     dir,
		URLTemplate: srv.URL + "/%d/%d/%d.png",
		MaxMemTiles: 16,
	})
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}

	stats, err := cache.PrefetchArea(context.Background(), 55.7558, 37.6173, 0.3, []int{16}, 0, nil)
	if err != nil {
		t.Fatalf("PrefetchArea: %v", err)
	}
	if stats.Total == 0 || stats.Downloaded != stats.Total || stats.Failed != 0 {
		t.Fatalf("unexpected prefetch stats: %+v", stats)
	}
	firstHits := hits.Load()

	// Second prefetch on same area must skip all existing disk tiles without hitting server.
	stats2, err := cache.PrefetchArea(context.Background(), 55.7558, 37.6173, 0.3, []int{16}, 0, nil)
	if err != nil {
		t.Fatalf("PrefetchArea 2: %v", err)
	}
	if stats2.Skipped != stats.Total || stats2.Downloaded != 0 || hits.Load() != firstHits {
		t.Fatalf("expected full disk skip, got stats2=%+v hits=%d->%d", stats2, firstHits, hits.Load())
	}

	// New Cache instance in strict offline mode must load tiles directly from disk.
	offlineCache, err := NewCache(Options{
		RootDir:     dir,
		URLTemplate: srv.URL + "/%d/%d/%d.png",
	})
	if err != nil {
		t.Fatalf("NewCache offline: %v", err)
	}
	offlineCache.SetOfflineOnly(true)

	keys := KeysForRadius(55.7558, 37.6173, 0.3, []int{16})
	img, ok := offlineCache.GetTile(keys[0].Z, keys[0].X, keys[0].Y)
	if !ok || img == nil {
		t.Fatalf("expected offline disk cache hit for %+v", keys[0])
	}

	cnt, size := offlineCache.DiskUsage()
	if cnt != stats.Total || size <= 0 {
		t.Fatalf("unexpected DiskUsage: count=%d size=%d", cnt, size)
	}
}

func TestCacheAsyncGetTile(t *testing.T) {
	tileBytes := makeTestPNG(color.RGBA{R: 50, G: 60, B: 70, A: 255})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(tileBytes)
	}))
	defer srv.Close()

	loaded := make(chan struct{}, 1)
	cache, err := NewCache(Options{
		RootDir:     t.TempDir(),
		URLTemplate: srv.URL + "/%d/%d/%d.png",
		OnLoaded: func() {
			select {
			case loaded <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}

	if _, ok := cache.GetTile(16, 39600, 20500); ok {
		t.Fatalf("expected initial cache miss")
	}
	select {
	case <-loaded:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for async tile load")
	}
	if img, ok := cache.GetTile(16, 39600, 20500); !ok || img == nil {
		t.Fatalf("expected cache hit after OnLoaded")
	}
}
