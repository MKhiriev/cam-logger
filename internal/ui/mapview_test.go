package ui

import (
	"math"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver/mobile"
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

func TestMapViewPinchZoomInOutAndAnchor(t *testing.T) {
	_ = test.NewApp()

	mv := NewMapView(nil)
	r := mv.CreateRenderer()
	r.Layout(fyne.NewSize(300, 300))

	target := model.CameraPoint{
		ID:               "cam-pinch-anchor",
		Type:             model.CameraSpeed,
		Latitude:         55.7558,
		Longitude:        37.6173,
		CameraAzimuthDeg: 0,
		HeadingSource:    "true",
		CreatedAt:        time.Now().UTC(),
	}
	mv.SetPoints([]model.CameraPoint{target})

	var stateUpdates int
	var lastFollow bool
	var lastZoom int
	var tappedCount int
	mv.SetCallbacks(
		func(model.CameraPoint) { tappedCount++ },
		func(follow bool, zoom int) {
			stateUpdates++
			lastFollow = follow
			lastZoom = zoom
		},
	)

	// Start with target at (210, 150) on screen: 60dp east of center at zoom 17.
	cx0, cy0 := model.LatLonToWorldPixel(target.Latitude, target.Longitude, 0)
	centerLat, centerLon := model.WorldPixelToLatLon(cx0-60.0/math.Exp2(17), cy0, 0)
	mv.CenterOnGPS()
	mv.SetSnapshot(model.SensorSnapshot{
		Latitude:    centerLat,
		Longitude:   centerLon,
		HasLocation: true,
	})

	// Pinch out around (210, 150): finger separation doubles (50dp -> 100dp) => +1.0 zoom.
	mv.TouchDown(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(185, 150)}, ID: 0})
	mv.TouchDown(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(235, 150)}, ID: 1})

	// Dragged events during pinch must not pan away.
	mv.Dragged(&fyne.DragEvent{Dragged: fyne.Delta{DX: 120, DY: -80}})

	mv.TouchMoved(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(160, 150)}, ID: 0})
	mv.TouchMoved(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(260, 150)}, ID: 1})

	_, _, zoomAfterIn, followAfterIn := mv.Viewport()
	if followAfterIn {
		t.Fatalf("expected followGPS=false after pinch zoom")
	}
	if zoomAfterIn != 18 || math.Abs(mv.zoomFloat-18.0) > 0.05 {
		t.Fatalf("expected zoom ~18 after doubling span, got int=%d float=%.3f", zoomAfterIn, mv.zoomFloat)
	}
	if stateUpdates == 0 || lastFollow || lastZoom != 18 {
		t.Fatalf("expected onState(false, 18), got updates=%d follow=%v zoom=%d", stateUpdates, lastFollow, lastZoom)
	}

	// Verify target stayed anchored at (210, 150) while zooming around (210, 150).
	if hit, ok := mv.HitTestMarker(fyne.NewPos(210, 150)); !ok || hit.ID != target.ID {
		t.Fatalf("expected anchor point to stay under pinch midpoint (210, 150), got ok=%v hit=%+v", ok, hit)
	}

	// Pinch in: halve separation (100dp -> 50dp) => back to ~17.0, then halve again -> ~16.0.
	mv.TouchMoved(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(185, 150)}, ID: 0})
	mv.TouchMoved(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(235, 150)}, ID: 1})
	mv.TouchMoved(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(197.5, 150)}, ID: 0})
	mv.TouchMoved(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(222.5, 150)}, ID: 1})

	_, _, zoomAfterOut, _ := mv.Viewport()
	if zoomAfterOut != 16 || math.Abs(mv.zoomFloat-16.0) > 0.05 {
		t.Fatalf("expected zoom ~16 after pinching in, got int=%d float=%.3f", zoomAfterOut, mv.zoomFloat)
	}

	// Simulate iOS lift order where finger 0 lifted while dragging (no TouchUp(0)),
	// Darwin reassigned ID 0 to remaining finger 1, and then DragEnd + TouchUp(0) arrive.
	mv.inFyneDrag = true
	mv.TouchUp(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(222.5, 150)}, ID: 0})
	mv.DragEnd()

	// Tap event immediately after pinch release must be suppressed.
	mv.Tapped(&fyne.PointEvent{Position: fyne.NewPos(210, 150)})
	if tappedCount != 0 {
		t.Fatalf("expected tap suppressed after pinch, got %d taps", tappedCount)
	}

	// Single-finger drag and marker tap must work cleanly after pinch ends.
	latBefore, lonBefore, _, _ := mv.Viewport()
	mv.TouchDown(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(150, 150)}, ID: 0})
	mv.TouchMoved(&mobile.TouchEvent{PointEvent: fyne.PointEvent{Position: fyne.NewPos(190, 150)}, ID: 0})
	mv.Dragged(&fyne.DragEvent{Dragged: fyne.Delta{DX: 40, DY: 0}})
	mv.DragEnd()

	latAfter, lonAfter, _, _ := mv.Viewport()
	if latAfter == latBefore && lonAfter == lonBefore {
		t.Fatalf("expected single-finger drag to pan after pinch ended")
	}

	mv.PanTo(target.Latitude, target.Longitude)
	mv.Tapped(&fyne.PointEvent{Position: fyne.NewPos(150, 150)})
	if tappedCount != 1 {
		t.Fatalf("expected normal tap to work after pinch, got %d taps", tappedCount)
	}
}

func TestMapViewScrolledZoomAndClamping(t *testing.T) {
	_ = test.NewApp()

	mv := NewMapView(nil)
	r := mv.CreateRenderer()
	r.Layout(fyne.NewSize(300, 300))

	// Scroll up -> zoom in, clamped at maxMapZoom.
	for i := 0; i < 40; i++ {
		mv.Scrolled(&fyne.ScrollEvent{
			PointEvent: fyne.PointEvent{Position: fyne.NewPos(120, 140)},
			Scrolled:   fyne.Delta{DY: 10},
		})
	}
	_, _, zMax, follow := mv.Viewport()
	if zMax != maxMapZoom || follow {
		t.Fatalf("expected clamped max zoom %d with follow=false, got zoom=%d follow=%v", maxMapZoom, zMax, follow)
	}

	// Scroll down -> zoom out, clamped at minMapZoom.
	for i := 0; i < 60; i++ {
		mv.Scrolled(&fyne.ScrollEvent{
			PointEvent: fyne.PointEvent{Position: fyne.NewPos(120, 140)},
			Scrolled:   fyne.Delta{DY: -10},
		})
	}
	_, _, zMin, _ := mv.Viewport()
	if zMin != minMapZoom {
		t.Fatalf("expected clamped min zoom %d, got %d", minMapZoom, zMin)
	}

	// Fractional zoom HitTestMarker & render must remain accurate.
	mv.ZoomDelta(2) // -> 16
	mv.Scrolled(&fyne.ScrollEvent{
		PointEvent: fyne.PointEvent{Position: fyne.NewPos(150, 150)},
		Scrolled:   fyne.Delta{DY: 30}, // +0.45 zoom -> 16.45
	})
	pt := model.CameraPoint{
		ID:        "frac-pt",
		Type:      model.CameraDPS,
		Latitude:  55.7558,
		Longitude: 37.6173,
	}
	mv.PanTo(pt.Latitude, pt.Longitude)
	mv.SetPoints([]model.CameraPoint{pt})
	if hit, ok := mv.HitTestMarker(fyne.NewPos(150, 150)); !ok || hit.ID != pt.ID {
		t.Fatalf("expected HitTestMarker hit at fractional zoom %.2f, got ok=%v hit=%+v", mv.zoomFloat, ok, hit)
	}
	img := r.(*mapRenderer).render(400, 400)
	if img.Bounds().Dx() != 400 || img.Bounds().Dy() != 400 {
		t.Fatalf("unexpected fractional render bounds: %+v", img.Bounds())
	}
}
