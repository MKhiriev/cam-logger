package alert

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"time"

	"github.com/rasul/cam-logger/internal/model"
)

// Config controls proximity and directional matching for Driver Mode alerts.
type Config struct {
	AlertRadiusM     float64
	ResetRadiusM     float64
	ApproachConeDeg  float64
	CameraFOVHalfDeg float64
	AllowRearFacing  bool
	Cooldown         time.Duration
}

// DefaultConfig returns tuned road-alert thresholds for urban and highway driving.
func DefaultConfig() Config {
	return Config{
		AlertRadiusM:     350.0,
		ResetRadiusM:     480.0,
		ApproachConeDeg:  55.0,
		CameraFOVHalfDeg: 60.0,
		AllowRearFacing:  false,
		Cooldown:         90 * time.Second,
	}
}

// Event describes a triggered road camera warning.
type Event struct {
	Point     model.CameraPoint
	DistanceM float64
	MessageRU string
}

// Detector tracks recently alerted cameras and evaluates incoming GPS snapshots.
type Detector struct {
	mu          sync.Mutex
	cfg         Config
	lastAlerted map[string]time.Time
}

// NewDetector creates a Detector initialized with DefaultConfig if zero fields are provided.
func NewDetector(cfg Config) *Detector {
	def := DefaultConfig()
	if cfg.AlertRadiusM <= 0 {
		cfg.AlertRadiusM = def.AlertRadiusM
	}
	if cfg.ResetRadiusM <= cfg.AlertRadiusM {
		cfg.ResetRadiusM = cfg.AlertRadiusM + 130.0
	}
	if cfg.ApproachConeDeg <= 0 {
		cfg.ApproachConeDeg = def.ApproachConeDeg
	}
	if cfg.CameraFOVHalfDeg <= 0 {
		cfg.CameraFOVHalfDeg = def.CameraFOVHalfDeg
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = def.Cooldown
	}
	return &Detector{
		cfg:         cfg,
		lastAlerted: make(map[string]time.Time),
	}
}

// SetAllowRearFacing enables or disables matching cameras facing along the travel vector ("в спину").
func (d *Detector) SetAllowRearFacing(allow bool) {
	d.mu.Lock()
	d.cfg.AllowRearFacing = allow
	d.mu.Unlock()
}

// AllowRearFacing reports whether rear-facing ("в спину") matches are enabled.
func (d *Detector) AllowRearFacing() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg.AllowRearFacing
}

// Reset clears cooldown memory (e.g., when toggling Driver Mode off/on).
func (d *Detector) Reset() {
	d.mu.Lock()
	clear(d.lastAlerted)
	d.mu.Unlock()
}

// Evaluate checks all camera points against the latest driver position and travel course.
func (d *Detector) Evaluate(snap model.SensorSnapshot, points []model.CameraPoint, now time.Time) []Event {
	if !snap.HasLocation {
		return nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	var events []Event
	for _, p := range points {
		dist := model.HaversineMeters(snap.Latitude, snap.Longitude, p.Latitude, p.Longitude)
		if dist > d.cfg.ResetRadiusM {
			delete(d.lastAlerted, p.ID)
			continue
		}
		if dist > d.cfg.AlertRadiusM {
			continue
		}
		if last, ok := d.lastAlerted[p.ID]; ok && now.Sub(last) < d.cfg.Cooldown {
			continue
		}

		// Ensure the camera lies ahead of the moving vehicle.
		if snap.GPSCourse >= 0 {
			bearingCarToCam := model.BearingDegrees(snap.Latitude, snap.Longitude, p.Latitude, p.Longitude)
			if model.AngleDiffDegrees(snap.GPSCourse, bearingCarToCam) > d.cfg.ApproachConeDeg {
				continue
			}
		}

		// Filter by the logged camera look direction so opposite-lane cameras do not cause false alerts.
		if p.HeadingSource != "unavailable" {
			bearingCamToCar := model.BearingDegrees(p.Latitude, p.Longitude, snap.Latitude, snap.Longitude)
			inFrontCone := model.AngleDiffDegrees(bearingCamToCar, p.CameraAzimuthDeg) <= d.cfg.CameraFOVHalfDeg
			inRearMatch := d.cfg.AllowRearFacing && snap.GPSCourse >= 0 &&
				model.AngleDiffDegrees(snap.GPSCourse, p.CameraAzimuthDeg) <= d.cfg.ApproachConeDeg
			if !inFrontCone && !inRearMatch {
				continue
			}
		}

		d.lastAlerted[p.ID] = now
		events = append(events, Event{
			Point:     p,
			DistanceM: dist,
			MessageRU: formatAlertMessageRU(p.Type, dist),
		})
	}

	sort.Slice(events, func(i, j int) bool {
		return events[i].DistanceM < events[j].DistanceM
	})
	return events
}

func formatAlertMessageRU(camType model.CameraType, distM float64) string {
	rounded := int(math.Round(distM/10.0)) * 10
	if rounded < 20 {
		rounded = 20
	}
	return fmt.Sprintf("Внимание, впереди %s, %d метров", camType.LabelRU(), rounded)
}
