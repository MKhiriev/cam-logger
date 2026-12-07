package alert

import (
	"strings"
	"testing"
	"time"

	"github.com/rasul/cam-logger/internal/model"
)

func TestDetectorDirectionalApproachAndCooldown(t *testing.T) {
	det := NewDetector(DefaultConfig())
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Camera at 55.7530, 37.6180 looking SOUTH (180 deg) at oncoming northbound drivers.
	camFront := model.CameraPoint{
		ID:               "cam-northbound-front",
		Type:             model.CameraSpeed,
		Latitude:         55.7530,
		Longitude:        37.6180,
		CameraAzimuthDeg: 180.0,
		HeadingSource:    "true",
	}

	// Opposite-lane camera right next to it, looking NORTH (0 deg) at southbound drivers.
	camOpposite := model.CameraPoint{
		ID:               "cam-southbound-opp",
		Type:             model.CameraMarking,
		Latitude:         55.7530,
		Longitude:        37.6181,
		CameraAzimuthDeg: 0.0,
		HeadingSource:    "true",
	}

	pts := []model.CameraPoint{camFront, camOpposite}

	// Car is ~220m SOUTH (55.7510), driving NORTH (course 0 deg) toward the cameras.
	snapApproaching := model.SensorSnapshot{
		Latitude:    55.7510,
		Longitude:   37.6180,
		GPSCourse:   0.0,
		HasLocation: true,
	}

	events := det.Evaluate(snapApproaching, pts, now)
	if len(events) != 1 {
		t.Fatalf("expected exactly 1 alert (for camFront only), got %d: %+v", len(events), events)
	}
	if events[0].Point.ID != camFront.ID {
		t.Fatalf("expected camFront alert, got %q", events[0].Point.ID)
	}
	if !strings.Contains(events[0].MessageRU, "Камера на скорость") {
		t.Errorf("unexpected Russian alert text: %q", events[0].MessageRU)
	}

	// Re-evaluating 5 seconds later must suppress duplicate alert via cooldown.
	if ev2 := det.Evaluate(snapApproaching, pts, now.Add(5*time.Second)); len(ev2) != 0 {
		t.Fatalf("expected cooldown suppression, got %+v", ev2)
	}

	// Car already passed the camera (now NORTH at 55.7540) still heading NORTH -> must not alert.
	snapPassed := model.SensorSnapshot{
		Latitude:    55.7540,
		Longitude:   37.6180,
		GPSCourse:   0.0,
		HasLocation: true,
	}
	det.Reset()
	if evPassed := det.Evaluate(snapPassed, []model.CameraPoint{camFront}, now.Add(2*time.Minute)); len(evPassed) != 0 {
		t.Fatalf("expected no alert after passing camera, got %+v", evPassed)
	}
}

func TestDetectorRearFacingToggleAndHysteresis(t *testing.T) {
	det := NewDetector(DefaultConfig())
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Rear-facing camera at 55.7530 pointing NORTH (0 deg), shooting northbound traffic from behind.
	camRear := model.CameraPoint{
		ID:               "cam-rear",
		Type:             model.CameraMarking,
		Latitude:         55.7530,
		Longitude:        37.6180,
		CameraAzimuthDeg: 0.0,
		HeadingSource:    "true",
	}

	snap := model.SensorSnapshot{
		Latitude:    55.7510,
		Longitude:   37.6180,
		GPSCourse:   0.0,
		HasLocation: true,
	}

	// Strict front-FOV default must NOT fire for rear-facing camera.
	if ev := det.Evaluate(snap, []model.CameraPoint{camRear}, now); len(ev) != 0 {
		t.Fatalf("expected 0 alerts with AllowRearFacing=false, got %+v", ev)
	}

	// Enabling AllowRearFacing catches it cleanly.
	det.SetAllowRearFacing(true)
	if ev := det.Evaluate(snap, []model.CameraPoint{camRear}, now); len(ev) != 1 {
		t.Fatalf("expected 1 alert with AllowRearFacing=true, got %+v", ev)
	}

	// Drive >500m away (55.7580) to reset hysteresis, then return -> should re-arm.
	snapFar := model.SensorSnapshot{
		Latitude:    55.7580,
		Longitude:   37.6180,
		GPSCourse:   0.0,
		HasLocation: true,
	}
	_ = det.Evaluate(snapFar, []model.CameraPoint{camRear}, now.Add(10*time.Second))

	if ev := det.Evaluate(snap, []model.CameraPoint{camRear}, now.Add(20*time.Second)); len(ev) != 1 {
		t.Fatalf("expected re-armed alert after leaving reset radius, got %+v", ev)
	}
}

func TestDetectorDPSAndParkingAlerts(t *testing.T) {
	det := NewDetector(DefaultConfig())
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	pts := []model.CameraPoint{
		{
			ID:               "dps-1",
			Type:             model.CameraDPS,
			Latitude:         55.7525,
			Longitude:        37.6180,
			CameraAzimuthDeg: 180.0,
			HeadingSource:    "true",
		},
		{
			ID:               "park-1",
			Type:             model.CameraParking,
			Latitude:         55.7530,
			Longitude:        37.6180,
			CameraAzimuthDeg: 180.0,
			HeadingSource:    "true",
		},
	}

	snap := model.SensorSnapshot{
		Latitude:    55.7510,
		Longitude:   37.6180,
		GPSCourse:   0.0,
		HasLocation: true,
	}

	events := det.Evaluate(snap, pts, now)
	if len(events) != 2 {
		t.Fatalf("expected 2 alerts, got %d: %+v", len(events), events)
	}
	if !strings.Contains(events[0].MessageRU, "Пост ДПС") {
		t.Errorf("expected DPS post alert first, got %q", events[0].MessageRU)
	}
	if !strings.Contains(events[1].MessageRU, "Камера на парковку") {
		t.Errorf("expected parking camera alert second, got %q", events[1].MessageRU)
	}
}
