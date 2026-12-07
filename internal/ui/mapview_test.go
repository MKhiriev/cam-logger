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
	pDPS := model.CameraPoint{
		ID:                 "cam-dps",
		Type:               model.CameraDPS,
		Latitude:           55.7559,
		Longitude:          37.6175,
		CameraAzimuthDeg:   270,
		HeadingSource:      "true",
		HeadingAccuracyDeg: 5,
		CreatedAt:          time.Now().UTC(),
	}
	pParking := model.CameraPoint{
		ID:                 "cam-parking",
		Type:               model.CameraParking,
		Latitude:           55.7557,
		Longitude:          37.6171,
		CameraAzimuthDeg:   135,
		HeadingSource:      "true",
		HeadingAccuracyDeg: 5,
		CreatedAt:          time.Now().UTC(),
	}
	mv.PanTo(p1.Latitude, p1.Longitude)
	mv.SetPoints([]model.CameraPoint{pFar, pDPS, pParking, p1})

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

	// Verify all four camera types map to distinct dot and cone colors.
	types := []model.CameraType{
		model.CameraMarking,
		model.CameraSpeed,
		model.CameraDPS,
		model.CameraParking,
	}
	seenDots := make(map[[4]uint8]model.CameraType)
	for _, tp := range types {
		dot, cone := markerColors(tp)
		key := [4]uint8{dot.R, dot.G, dot.B, dot.A}
		if prev, dup := seenDots[key]; dup {
			t.Fatalf("duplicate marker color for %s and %s: %+v", prev, tp, dot)
		}
		seenDots[key] = tp
		if cone.A == 0 {
			t.Fatalf("expected visible cone alpha for %s", tp)
		}
	}
}
