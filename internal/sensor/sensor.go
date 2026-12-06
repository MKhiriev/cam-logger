package sensor

import (
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"github.com/rasul/cam-logger/internal/model"
)

// Manager holds the latest GPS/compass snapshot and coordinates platform sensor updates.
type Manager struct {
	mu       sync.RWMutex
	latest   model.SensorSnapshot
	onUpdate func(model.SensorSnapshot)
	stopFn   func()
}

// NewManager creates a sensor Manager initialized with safe defaults.
func NewManager() *Manager {
	return &Manager{
		latest: model.SensorSnapshot{
			TrueHeading: -1,
			GPSCourse:   -1,
			AuthStatus:  "not_determined",
		},
	}
}

// Subscribe registers a callback triggered whenever GPS, heading, or permission state changes.
// Callbacks may fire from background or native threads; callers updating Fyne UI must wrap work in fyne.Do.
func (m *Manager) Subscribe(fn func(model.SensorSnapshot)) {
	m.mu.Lock()
	m.onUpdate = fn
	snap := m.latest
	m.mu.Unlock()
	if fn != nil {
		fn(snap)
	}
}

// Latest returns the most recent sensor snapshot.
func (m *Manager) Latest() model.SensorSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.latest
}

// Start begins receiving location and heading updates from the host platform.
func (m *Manager) Start(win fyne.Window) {
	startPlatform(win, m)
}

// Stop halts platform location and heading updates.
func (m *Manager) Stop() {
	m.mu.Lock()
	fn := m.stopFn
	m.stopFn = nil
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
	stopPlatform()
}

// HapticTap triggers a short tactile confirmation on supported mobile hardware.
func (m *Manager) HapticTap() {
	hapticPlatform()
}

// SetDriverMode toggles high-accuracy background GPS + audio session readiness for in-car alerts.
func (m *Manager) SetDriverMode(enabled bool) {
	setDriverModePlatform(enabled)
}

// SpeakAlert announces a camera alert via iOS speech synthesis (ducking music/other audio).
func (m *Manager) SpeakAlert(text string) {
	if text == "" {
		return
	}
	speakAlertPlatform(text)
}

func (m *Manager) setStopFn(fn func()) {
	m.mu.Lock()
	m.stopFn = fn
	m.mu.Unlock()
}

func (m *Manager) updateLocation(lat, lon, hAcc, course float64) {
	m.mu.Lock()
	m.latest.Latitude = lat
	m.latest.Longitude = lon
	m.latest.HorizontalAccuracyM = hAcc
	m.latest.GPSCourse = course
	m.latest.HasLocation = true
	m.latest.LastError = ""
	m.latest.UpdatedAt = time.Now().UTC()
	snap := m.latest
	cb := m.onUpdate
	m.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

func (m *Manager) updateHeading(trueHeading, magHeading, headingAcc float64, available bool) {
	m.mu.Lock()
	m.latest.HeadingAvailable = available
	if available && headingAcc >= 0 {
		m.latest.TrueHeading = trueHeading
		m.latest.MagneticHeading = magHeading
		m.latest.HeadingAccuracy = headingAcc
		m.latest.HasHeading = true
	} else if !available {
		m.latest.HasHeading = false
		m.latest.TrueHeading = -1
		m.latest.HeadingAccuracy = -1
	} else {
		// Uncalibrated sample: keep availability true, record negative accuracy for UI warning.
		m.latest.HeadingAccuracy = headingAcc
	}
	m.latest.UpdatedAt = time.Now().UTC()
	snap := m.latest
	cb := m.onUpdate
	m.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}

func (m *Manager) updateAuth(status, errMsg string) {
	m.mu.Lock()
	if status != "" {
		m.latest.AuthStatus = status
	}
	m.latest.LastError = errMsg
	m.latest.UpdatedAt = time.Now().UTC()
	snap := m.latest
	cb := m.onUpdate
	m.mu.Unlock()

	if cb != nil {
		cb(snap)
	}
}
