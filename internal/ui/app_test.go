package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/rasul/cam-logger/internal/alert"
	"github.com/rasul/cam-logger/internal/model"
	"github.com/rasul/cam-logger/internal/sensor"
	"github.com/rasul/cam-logger/internal/storage"
)

func TestControllerEvaluateDriverAlerts(t *testing.T) {
	st, err := storage.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	err = st.Add(model.CameraPoint{
		ID:               "cam-alert-1",
		Type:             model.CameraSpeed,
		Latitude:         55.7530,
		Longitude:        37.6180,
		CameraAzimuthDeg: 180.0,
		HeadingSource:    "true",
		CreatedAt:        time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("Store.Add: %v", err)
	}

	c := &Controller{
		store:    st,
		sensor:   sensor.NewManager(),
		detector: alert.NewDetector(alert.DefaultConfig()),
	}

	snap := model.SensorSnapshot{
		Latitude:    55.7510,
		Longitude:   37.6180,
		GPSCourse:   0.0,
		HasLocation: true,
	}

	// Off by default -> must not trigger.
	if msg := c.evaluateDriverAlerts(snap); msg != "" {
		t.Fatalf("expected empty message when driverMode=false, got %q", msg)
	}

	// Enable driver mode -> must return warning message once, then suppress duplicate.
	c.driverMode.Store(true)
	msg := c.evaluateDriverAlerts(snap)
	if !strings.Contains(msg, "Камера на скорость") {
		t.Fatalf("expected speed camera warning, got %q", msg)
	}
	if msg2 := c.evaluateDriverAlerts(snap); msg2 != "" {
		t.Fatalf("expected cooldown suppression on repeat tick, got %q", msg2)
	}
}
