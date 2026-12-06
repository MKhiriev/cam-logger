package tiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rasul/cam-logger/internal/model"
)

const (
	DefaultURLTemplate = "https://tile.openstreetmap.org/%d/%d/%d.png"
	DefaultUserAgent   = "CamLogger/0.1 (personal-ios-road-camera-logger)"
	defaultMaxMemTiles = 160
	maxPrefetchTiles   = 600
)

// TileKey identifies a single XYZ Web Mercator tile.
type TileKey struct {
	Z int
	X int
	Y int
}

// Cache manages permanent disk storage and fast RAM LRU caching of map tiles.
type Cache struct {
	tilesDir    string
	urlTemplate string
	userAgent   string
	client      *http.Client

	maxMem int

	mu       sync.Mutex
	mem      map[TileKey]image.Image
	order    []TileKey
	inflight map[TileKey]bool

	sem         chan struct{}
	offlineOnly atomic.Bool
	onLoaded    func()
}

// Options configures a tile Cache instance.
type Options struct {
	RootDir     string
	URLTemplate string
	UserAgent   string
	MaxMemTiles int
	HTTPClient  *http.Client
	OnLoaded    func()
}

// NewCache initializes a persistent tile cache under <RootDir>/tiles.
func NewCache(opts Options) (*Cache, error) {
	if opts.RootDir == "" {
		return nil, errors.New("tiles cache RootDir must not be empty")
	}
	tilesDir := filepath.Join(opts.RootDir, "tiles")
	if err := os.MkdirAll(tilesDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tiles dir: %w", err)
	}
	tpl := opts.URLTemplate
	if tpl == "" {
		tpl = DefaultURLTemplate
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	maxMem := opts.MaxMemTiles
	if maxMem <= 0 {
		maxMem = defaultMaxMemTiles
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &Cache{
		tilesDir:    tilesDir,
		urlTemplate: tpl,
		userAgent:   ua,
		client:      client,
		maxMem:      maxMem,
		mem:         make(map[TileKey]image.Image, maxMem),
		order:       make([]TileKey, 0, maxMem),
		inflight:    make(map[TileKey]bool),
		sem:         make(chan struct{}, 2),
		onLoaded:    opts.OnLoaded,
	}, nil
}

// Dir returns the directory path holding cached PNG tiles.
func (c *Cache) Dir() string {
	return c.tilesDir
}

// SetOfflineOnly enables or disables background network fetching.
func (c *Cache) SetOfflineOnly(offline bool) {
	c.offlineOnly.Store(offline)
}

// OfflineOnly reports whether network tile requests are disabled.
func (c *Cache) OfflineOnly() bool {
	return c.offlineOnly.Load()
}

// SetOnLoaded registers a callback invoked after a background tile download succeeds.
func (c *Cache) SetOnLoaded(fn func()) {
	c.mu.Lock()
	c.onLoaded = fn
	c.mu.Unlock()
}

// TilePath returns the local disk path for a tile.
func (c *Cache) TilePath(z, x, y int) string {
	return filepath.Join(c.tilesDir, fmt.Sprintf("%d", z), fmt.Sprintf("%d", x), fmt.Sprintf("%d.png", y))
}

// GetTile returns a cached tile image from RAM or disk, or triggers async download if online.
func (c *Cache) GetTile(z, x, y int) (image.Image, bool) {
	maxIdx := (1 << z) - 1
	if z < 0 || z > 20 || y < 0 || y > maxIdx {
		return nil, false
	}
	// Wrap X horizontally across the antimeridian.
	wx := ((x % (maxIdx + 1)) + (maxIdx + 1)) % (maxIdx + 1)
	key := TileKey{Z: z, X: wx, Y: y}

	c.mu.Lock()
	if img, ok := c.mem[key]; ok {
		c.touchLocked(key)
		c.mu.Unlock()
		return img, true
	}
	c.mu.Unlock()

	if img, ok := c.loadFromDisk(key); ok {
		c.putMem(key, img)
		return img, true
	}

	if !c.offlineOnly.Load() {
		c.scheduleDownload(key)
	}
	return nil, false
}

func (c *Cache) loadFromDisk(key TileKey) (image.Image, bool) {
	p := c.TilePath(key.Z, key.X, key.Y)
	f, err := os.Open(p)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	img, err := png.Decode(f)
	if err != nil {
		return nil, false
	}
	return img, true
}

func (c *Cache) scheduleDownload(key TileKey) {
	c.mu.Lock()
	if c.inflight[key] {
		c.mu.Unlock()
		return
	}
	c.inflight[key] = true
	c.mu.Unlock()

	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.inflight, key)
			c.mu.Unlock()
		}()

		c.sem <- struct{}{}
		defer func() { <-c.sem }()

		if c.offlineOnly.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		img, err := c.fetchAndSave(ctx, key)
		if err != nil {
			return
		}
		c.putMem(key, img)

		c.mu.Lock()
		cb := c.onLoaded
		c.mu.Unlock()
		if cb != nil {
			cb()
		}
	}()
}

func (c *Cache) fetchAndSave(ctx context.Context, key TileKey) (image.Image, error) {
	url := fmt.Sprintf(c.urlTemplate, key.Z, key.X, key.Y)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tile http status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode png tile: %w", err)
	}

	target := c.TilePath(key.Z, key.X, key.Y)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, err
	}
	if err := writeTileAtomic(target, raw); err != nil {
		return nil, err
	}
	return img, nil
}

func (c *Cache) putMem(key TileKey, img image.Image) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.mem[key]; exists {
		c.mem[key] = img
		c.touchLocked(key)
		return
	}
	if len(c.order) >= c.maxMem {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.mem, evict)
	}
	c.mem[key] = img
	c.order = append(c.order, key)
}

func (c *Cache) touchLocked(key TileKey) {
	for i, k := range c.order {
		if k == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			c.order = append(c.order, key)
			return
		}
	}
}

// PrefetchStats summarizes an offline area download operation.
type PrefetchStats struct {
	Total      int
	Downloaded int
	Skipped    int
	Failed     int
}

// KeysForRadius calculates XYZ tile keys covering a square of +/- radiusKm around (lat, lon) for each zoom.
func KeysForRadius(lat, lon, radiusKm float64, zooms []int) []TileKey {
	if radiusKm <= 0 {
		radiusKm = 1.0
	}
	latDelta := radiusKm / 111.32
	cosLat := math.Cos(model.ClampLat(lat) * math.Pi / 180.0)
	if cosLat < 0.1 {
		cosLat = 0.1
	}
	lonDelta := radiusKm / (111.32 * cosLat)

	minLat, maxLat := model.ClampLat(lat-latDelta), model.ClampLat(lat+latDelta)
	minLon, maxLon := model.NormalizeLon(lon-lonDelta), model.NormalizeLon(lon+lonDelta)

	var keys []TileKey
	for _, z := range zooms {
		if z < 0 || z > 19 {
			continue
		}
		x1, y2 := model.LatLonToTile(minLat, minLon, z)
		x2, y1 := model.LatLonToTile(maxLat, maxLon, z)
		if x1 > x2 {
			x1, x2 = x2, x1
		}
		if y1 > y2 {
			y1, y2 = y2, y1
		}
		for x := x1; x <= x2; x++ {
			for y := y1; y <= y2; y++ {
				keys = append(keys, TileKey{Z: z, X: x, Y: y})
				if len(keys) >= maxPrefetchTiles {
					return keys
				}
			}
		}
	}
	return keys
}

// PrefetchArea downloads missing tiles in the radius sequentially and saves them permanently to disk.
func (c *Cache) PrefetchArea(ctx context.Context, lat, lon, radiusKm float64, zooms []int, delay time.Duration, onProgress func(PrefetchStats)) (PrefetchStats, error) {
	keys := KeysForRadius(lat, lon, radiusKm, zooms)
	stats := PrefetchStats{Total: len(keys)}

	for _, key := range keys {
		select {
		case <-ctx.Done():
			return stats, ctx.Err()
		default:
		}

		target := c.TilePath(key.Z, key.X, key.Y)
		if _, err := os.Stat(target); err == nil {
			stats.Skipped++
			if onProgress != nil {
				onProgress(stats)
			}
			continue
		}

		img, err := c.fetchAndSave(ctx, key)
		if err != nil {
			stats.Failed++
		} else {
			c.putMem(key, img)
			stats.Downloaded++
		}
		if onProgress != nil {
			onProgress(stats)
		}

		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return stats, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return stats, nil
}

// DiskUsage walks the tile directory and returns cached tile count and total size in bytes.
func (c *Cache) DiskUsage() (count int, bytesTotal int64) {
	_ = filepath.WalkDir(c.tilesDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if filepath.Ext(d.Name()) == ".png" {
			count++
			if info, err := d.Info(); err == nil {
				bytesTotal += info.Size()
			}
		}
		return nil
	})
	return count, bytesTotal
}

func writeTileAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".tile-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
