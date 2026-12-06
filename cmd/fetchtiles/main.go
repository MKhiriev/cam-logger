package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/rasul/cam-logger/internal/tiles"
)

func main() {
	lat := flag.Float64("lat", 55.7558, "Center latitude")
	lon := flag.Float64("lon", 37.6173, "Center longitude")
	radius := flag.Float64("radius", 1.5, "Half-side radius in km around center")
	zoomsStr := flag.String("zooms", "15,16,17", "Comma-separated zoom levels")
	outDir := flag.String("out", ".", "Root directory where tiles/{z}/{x}/{y}.png will be stored")
	delayMs := flag.Int("delay", 120, "Delay between tile HTTP requests in milliseconds")
	flag.Parse()

	var zooms []int
	for _, part := range strings.Split(*zoomsStr, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		z, err := strconv.Atoi(part)
		if err != nil {
			log.Fatalf("invalid zoom %q: %v", part, err)
		}
		zooms = append(zooms, z)
	}
	if len(zooms) == 0 {
		log.Fatal("no valid zoom levels specified")
	}

	cache, err := tiles.NewCache(tiles.Options{RootDir: *outDir})
	if err != nil {
		log.Fatalf("init tile cache: %v", err)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	fmt.Printf("Caching tiles around (%.4f, %.4f), radius=%.2f km, zooms=%v -> %s\n", *lat, *lon, *radius, zooms, cache.Dir())
	stats, err := cache.PrefetchArea(ctx, *lat, *lon, *radius, zooms, time.Duration(*delayMs)*time.Millisecond, func(st tiles.PrefetchStats) {
		done := st.Downloaded + st.Skipped + st.Failed
		fmt.Printf("\rProgress: %d/%d (downloaded=%d skipped=%d failed=%d)", done, st.Total, st.Downloaded, st.Skipped, st.Failed)
	})
	fmt.Println()
	if err != nil {
		log.Fatalf("prefetch aborted: %v", err)
	}
	cnt, size := cache.DiskUsage()
	fmt.Printf("Done! Downloaded=%d Skipped=%d Failed=%d. Total cached tiles=%d (%.2f MB)\n",
		stats.Downloaded, stats.Skipped, stats.Failed, cnt, float64(size)/(1024*1024))
}
