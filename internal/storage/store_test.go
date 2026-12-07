package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rasul/cam-logger/internal/model"
)

func TestStoreAddDeleteUndoAndReload(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	p1 := model.CameraPoint{
		ID:                  "cam-1",
		Type:                model.CameraMarking,
		Latitude:            55.751,
		Longitude:           37.618,
		HorizontalAccuracyM: 5.0,
		CameraAzimuthDeg:    90.0,
		HeadingSource:       "true",
		HeadingAccuracyDeg:  10.0,
		CreatedAt:           time.Now().UTC(),
	}
	p2 := model.CameraPoint{
		ID:                  "cam-2",
		Type:                model.CameraSpeed,
		Latitude:            55.752,
		Longitude:           37.619,
		HorizontalAccuracyM: 4.0,
		CameraAzimuthDeg:    180.0,
		HeadingSource:       "true",
		HeadingAccuracyDeg:  8.0,
		CreatedAt:           time.Now().UTC(),
	}
	p3 := model.CameraPoint{
		ID:                  "cam-3",
		Type:                model.CameraDPS,
		Latitude:            55.753,
		Longitude:           37.620,
		HorizontalAccuracyM: 6.0,
		CameraAzimuthDeg:    270.0,
		HeadingSource:       "true",
		HeadingAccuracyDeg:  9.0,
		CreatedAt:           time.Now().UTC(),
	}
	p4 := model.CameraPoint{
		ID:                  "cam-4",
		Type:                model.CameraParking,
		Latitude:            55.754,
		Longitude:           37.621,
		HorizontalAccuracyM: 5.5,
		CameraAzimuthDeg:    45.0,
		HeadingSource:       "true",
		HeadingAccuracyDeg:  7.0,
		CreatedAt:           time.Now().UTC(),
	}

	if err := s.Add(p1); err != nil {
		t.Fatalf("Add p1: %v", err)
	}
	if err := s.Add(p2); err != nil {
		t.Fatalf("Add p2: %v", err)
	}
	if err := s.Add(p3); err != nil {
		t.Fatalf("Add p3: %v", err)
	}
	if err := s.Add(p4); err != nil {
		t.Fatalf("Add p4: %v", err)
	}

	counts := s.Counts()
	if counts.Total != 4 || counts.Marking != 1 || counts.Speed != 1 || counts.DPS != 1 || counts.Parking != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}

	// Verify JSON, GeoJSON, and SpeedCam TXT files exist and contain all points.
	jsonPath, geoPath, speedCamPath := s.Paths()
	if _, err := os.Stat(jsonPath); err != nil {
		t.Fatalf("missing json file: %v", err)
	}
	geoRaw, err := os.ReadFile(geoPath)
	if err != nil {
		t.Fatalf("missing geojson file: %v", err)
	}
	if !strings.Contains(string(geoRaw), "cam-1") || !strings.Contains(string(geoRaw), "cam-2") ||
		!strings.Contains(string(geoRaw), "cam-3") || !strings.Contains(string(geoRaw), "cam-4") {
		t.Fatalf("geojson missing expected IDs: %s", string(geoRaw))
	}
	speedCamRaw, err := os.ReadFile(speedCamPath)
	if err != nil {
		t.Fatalf("missing speedcam.txt file: %v", err)
	}
	if !strings.Contains(string(speedCamRaw), "IDX,X,Y,TYPE,SPEED,DIRTYPE,DIRECTION") ||
		!strings.Contains(string(speedCamRaw), "1,37.618000,55.751000,3,0,1,90") ||
		!strings.Contains(string(speedCamRaw), "2,37.619000,55.752000,1,60,1,180") ||
		!strings.Contains(string(speedCamRaw), "3,37.620000,55.753000,5,0,1,270") ||
		!strings.Contains(string(speedCamRaw), "4,37.621000,55.754000,7,0,1,45") {
		t.Fatalf("unexpected speedcam.txt contents:\n%s", string(speedCamRaw))
	}

	// Reload in a fresh Store instance.
	s2, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reload NewStore: %v", err)
	}
	if len(s2.All()) != 4 {
		t.Fatalf("reloaded %d points, want 4", len(s2.All()))
	}

	// Delete p1 by ID (simulates tapping marker on map and confirming delete).
	deleted, err := s2.DeleteByID("cam-1")
	if err != nil || !deleted {
		t.Fatalf("DeleteByID failed: deleted=%v err=%v", deleted, err)
	}
	if got := s2.All(); len(got) != 3 || got[0].ID != "cam-2" {
		t.Fatalf("after DeleteByID got %+v", got)
	}

	// Undo last remaining item.
	removed, err := s2.UndoLast()
	if err != nil || removed == nil || removed.ID != "cam-4" {
		t.Fatalf("UndoLast failed: removed=%+v err=%v", removed, err)
	}
	if len(s2.All()) != 2 {
		t.Fatalf("expected 2 points after undo")
	}

	// Ensure no leftover temp files remain.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(filepath.Base(e.Name()), ".tmp-") {
			t.Errorf("leftover temp file found: %s", e.Name())
		}
	}
}
