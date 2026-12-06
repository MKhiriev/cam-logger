package ui

import (
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"

	"github.com/rasul/cam-logger/internal/model"
)

func TestMapViewHitTestAndPan(t *testing.T) {
	_ = test.NewApp()

	mv := NewMapView(nil)
	r := mv.CreateRenderer()
	r.Layout(fyne.NewSize(300, 300))

	p1 := model.CameraPoint{
		ID:                 "cam-center",
		Type:               model.CameraSpeed,
		Latitude:           55.7558,
		Longitude:          37.6173,
		CameraAzimuthDeg:   45,
		HeadingSource:      "true",
		HeadingAccuracyDeg: 5,
		CreatedAt:          time.Now().UTC(),
	}
	pFar := model.CameraPoint{
		ID:                 "cam-far",
		Type:               model.CameraMarking,
		Latitude:           55.7658,
		Longitude:          37.6373,
		CameraAzimuthDeg:   180,
		HeadingSource:      "true",
		HeadingAccuracyDeg: 5,
		CreatedAt:          time.Now().UTC(),
	}
	mv.PanTo(p1.Latitude, p1.Longitude)
	mv.SetPoints([]model.CameraPoint{pFar, p1})

	var tappedID string
	mv.SetCallbacks(func(pt model.CameraPoint) {
		tappedID = pt.ID
	}, nil)

	// Center of 300x300 map corresponds to p1; tap slightly offset within touch radius.
	mv.Tapped(&fyne.PointEvent{Position: fyne.NewPos(160, 155)})
	if tappedID != "cam-center" {
		t.Fatalf("expected cam-center tapped, got %q", tappedID)
	}

	// Tap far away should miss and clear selection.
	tappedID = ""
	mv.Tapped(&fyne.PointEvent{Position: fyne.NewPos(10, 10)})
	if tappedID != "" {
		t.Fatalf("expected no marker hit at (10,10), got %q", tappedID)
	}

	// Render a frame to verify raster generation does not panic with markers and GPS cone.
	mv.SetSnapshot(model.SensorSnapshot{
		Latitude:            55.7558,
		Longitude:           37.6173,
		HorizontalAccuracyM: 6,
		TrueHeading:         90,
		HeadingAccuracy:     5,
		HasLocation:         true,
		HasHeading:          true,
		HeadingAvailable:    true,
	})
	img := r.(*mapRenderer).render(600, 600)
	if img.Bounds().Dx() != 600 || img.Bounds().Dy() != 600 {
		t.Fatalf("unexpected rendered bounds: %+v", img.Bounds())
	}
}
