package model

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func TestNormalizeAndCardinalRU(t *testing.T) {
	cases := []struct {
		deg  float64
		norm float64
		card string
	}{
		{0, 0, "С"},
		{360, 0, "С"},
		{-10, 350, "С"},
		{45, 45, "СВ"},
		{90, 90, "В"},
		{135, 135, "ЮВ"},
		{180, 180, "Ю"},
		{225, 225, "ЮЗ"},
		{270, 270, "З"},
		{315, 315, "СЗ"},
		{725, 5, "С"},
	}
	for _, tc := range cases {
		if got := NormalizeDegrees(tc.deg); math.Abs(got-tc.norm) > 1e-9 {
			t.Errorf("NormalizeDegrees(%v) = %v, want %v", tc.deg, got, tc.norm)
		}
		if got := CardinalRU(tc.deg); got != tc.card {
			t.Errorf("CardinalRU(%v) = %q, want %q", tc.deg, got, tc.card)
		}
	}
}

func TestEffectiveHeading(t *testing.T) {
	s := SensorSnapshot{
		HasHeading:      true,
		HeadingAccuracy: 5,
		TrueHeading:     142.3,
		MagneticHeading: 135.0,
	}
	deg, src := s.EffectiveHeading()
	if src != "true" || math.Abs(deg-142.3) > 1e-9 {
		t.Fatalf("got (%v, %q), want (142.3, true)", deg, src)
	}

	s.TrueHeading = -1
	deg, src = s.EffectiveHeading()
	if src != "magnetic" || math.Abs(deg-135.0) > 1e-9 {
		t.Fatalf("got (%v, %q), want (135.0, magnetic)", deg, src)
	}

	s.HeadingAccuracy = -1
	_, src = s.EffectiveHeading()
	if src != "unavailable" {
		t.Fatalf("expected unavailable when HeadingAccuracy < 0, got %q", src)
	}
}

func TestMercatorRoundTrip(t *testing.T) {
	lat, lon := 55.7558, 37.6173
	for _, zoom := range []int{14, 17, 19} {
		px, py := LatLonToWorldPixel(lat, lon, zoom)
		gotLat, gotLon := WorldPixelToLatLon(px, py, zoom)
		if math.Abs(gotLat-lat) > 1e-6 || math.Abs(gotLon-lon) > 1e-6 {
			t.Errorf("zoom %d roundtrip mismatch: got (%v,%v), want (%v,%v)", zoom, gotLat, gotLon, lat, lon)
		}
	}
}

func TestBuildGeoJSON(t *testing.T) {
	ts := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	pts := []CameraPoint{
		{
			ID:                  "cam-1",
			Type:                CameraSpeed,
			Latitude:            55.75,
			Longitude:           37.61,
			HorizontalAccuracyM: 4.5,
			CameraAzimuthDeg:    142.44,
			HeadingSource:       "true",
			HeadingAccuracyDeg:  8,
			CreatedAt:           ts,
		},
	}
	raw, err := BuildGeoJSON(pts)
	if err != nil {
		t.Fatalf("BuildGeoJSON failed: %v", err)
	}
	var parsed geoJSONCollection
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if parsed.Type != "FeatureCollection" || len(parsed.Features) != 1 {
		t.Fatalf("unexpected GeoJSON structure: %+v", parsed)
	}
	f := parsed.Features[0]
	if f.Geometry.Coordinates[0] != 37.61 || f.Geometry.Coordinates[1] != 55.75 {
		t.Errorf("unexpected coordinates [lon, lat]: %+v", f.Geometry.Coordinates)
	}
	if f.Properties.AzimuthDeg != 142.4 || f.Properties.Cardinal != "ЮВ" {
		t.Errorf("unexpected properties: %+v", f.Properties)
	}
}

func TestBuildSpeedCamTXTAndGeodesy(t *testing.T) {
	pts := []CameraPoint{
		{
			ID:               "c1",
			Type:             CameraSpeed,
			Latitude:         55.751000,
			Longitude:        37.618000,
			CameraAzimuthDeg: 359.6,
			HeadingSource:    "true",
		},
		{
			ID:               "c2",
			Type:             CameraMarking,
			Latitude:         55.752000,
			Longitude:        37.619000,
			CameraAzimuthDeg: 90.0,
			HeadingSource:    "unavailable",
		},
		{
			ID:               "c3",
			Type:             CameraDPS,
			Latitude:         55.753000,
			Longitude:        37.620000,
			CameraAzimuthDeg: 180.0,
			HeadingSource:    "true",
		},
		{
			ID:               "c4",
			Type:             CameraParking,
			Latitude:         55.754000,
			Longitude:        37.621000,
			CameraAzimuthDeg: 270.0,
			HeadingSource:    "magnetic",
		},
	}

	txt := string(BuildSpeedCamTXT(pts, 60))
	lines := strings.Split(strings.TrimSpace(txt), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected header + 4 rows, got %d:\n%s", len(lines), txt)
	}
	if lines[0] != "IDX,X,Y,TYPE,SPEED,DIRTYPE,DIRECTION" {
		t.Errorf("unexpected header: %q", lines[0])
	}
	if lines[1] != "1,37.618000,55.751000,1,60,1,0" {
		t.Errorf("unexpected row 1: %q", lines[1])
	}
	if lines[2] != "2,37.619000,55.752000,3,0,0,0" {
		t.Errorf("unexpected row 2: %q", lines[2])
	}
	if lines[3] != "3,37.620000,55.753000,5,0,1,180" {
		t.Errorf("unexpected row 3: %q", lines[3])
	}
	if lines[4] != "4,37.621000,55.754000,7,0,1,270" {
		t.Errorf("unexpected row 4: %q", lines[4])
	}

	// ~111.19 km per degree latitude -> ~111.2m for 0.001 deg north.
	d := HaversineMeters(55.750, 37.618, 55.751, 37.618)
	if d < 105 || d > 118 {
		t.Errorf("unexpected haversine distance: %v", d)
	}
	b := BearingDegrees(55.750, 37.618, 55.751, 37.618)
	if AngleDiffDegrees(b, 0) > 0.5 {
		t.Errorf("expected due north bearing (~0), got %v", b)
	}
	if AngleDiffDegrees(350, 10) != 20 {
		t.Errorf("expected angle diff 20, got %v", AngleDiffDegrees(350, 10))
	}
}

func TestCameraTypeLabels(t *testing.T) {
	cases := []struct {
		typ   CameraType
		label string
		short string
	}{
		{CameraMarking, "Камера на разметку", "Разметка"},
		{CameraSpeed, "Камера на скорость", "Скорость"},
		{CameraDPS, "Пост ДПС", "Пост ДПС"},
		{CameraParking, "Камера на парковку", "Парковка"},
	}
	for _, tc := range cases {
		if got := tc.typ.LabelRU(); got != tc.label {
			t.Errorf("%q.LabelRU() = %q, want %q", tc.typ, got, tc.label)
		}
		if got := tc.typ.ShortLabelRU(); got != tc.short {
			t.Errorf("%q.ShortLabelRU() = %q, want %q", tc.typ, got, tc.short)
		}
	}
}
