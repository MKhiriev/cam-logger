//go:build !ios

package sensor

import (
	"log"
	"math"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
)

var stubDriverMode atomic.Bool

func startPlatform(_ fyne.Window, m *Manager) {
	done := make(chan struct{})
	m.setStopFn(func() {
		close(done)
	})

	// Seed desktop simulation near central Moscow so map preview and FOV rotation work immediately.
	baseLat := 55.7558
	baseLon := 37.6173
	heading := 35.0

	m.updateAuth("authorized_when_in_use", "")
	m.updateLocation(baseLat, baseLon, 5.0, heading)
	m.updateHeading(heading, heading-9.0, 5.0, true)

	go func() {
		ticker := time.NewTicker(600 * time.Millisecond)
		defer ticker.Stop()

		step := 0
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				step++
				heading = math.Mod(heading+6.0, 360.0)
				lat := baseLat + 0.00015*math.Cos(float64(step)*0.08)
				lon := baseLon + 0.00020*math.Sin(float64(step)*0.08)
				m.updateLocation(lat, lon, 4.5, heading)
				m.updateHeading(heading, math.Mod(heading+351.0, 360.0), 5.0, true)
			}
		}
	}()
}

func stopPlatform() {}

func hapticPlatform() {}

func setDriverModePlatform(enabled bool) {
	stubDriverMode.Store(enabled)
}

func speakAlertPlatform(text string) {
	log.Printf("[DriverAlert TTS] %s", text)
}
