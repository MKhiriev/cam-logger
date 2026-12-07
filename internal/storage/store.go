package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/rasul/cam-logger/internal/model"
)

const (
	camerasJSONName    = "cameras.json"
	camerasGeoJSONName = "cameras.geojson"
	speedCamTXTName    = "speedcam.txt"
)

// Store keeps logged camera points in memory and persists them atomically to JSON and GeoJSON files.
type Store struct {
	rootDir string
	mu      sync.RWMutex
	points  []model.CameraPoint
}

// NewStore initializes a Store rooted at rootDir and loads any previously saved points.
func NewStore(rootDir string) (*Store, error) {
	if rootDir == "" {
		return nil, errors.New("storage rootDir must not be empty")
	}
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return nil, fmt.Errorf("create storage dir: %w", err)
	}
	s := &Store{
		rootDir: rootDir,
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Paths returns the full paths to the JSON, GeoJSON, and SpeedCam TXT files on disk.
func (s *Store) Paths() (jsonPath, geoJSONPath, speedCamPath string) {
	return filepath.Join(s.rootDir, camerasJSONName),
		filepath.Join(s.rootDir, camerasGeoJSONName),
		filepath.Join(s.rootDir, speedCamTXTName)
}

func (s *Store) load() error {
	jsonPath, _, _ := s.Paths()
	raw, err := os.ReadFile(jsonPath)
	if errors.Is(err, os.ErrNotExist) {
		s.points = []model.CameraPoint{}
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", jsonPath, err)
	}
	if len(raw) == 0 {
		s.points = []model.CameraPoint{}
		return nil
	}
	var pts []model.CameraPoint
	if err := json.Unmarshal(raw, &pts); err != nil {
		return fmt.Errorf("parse %s: %w", jsonPath, err)
	}
	s.points = pts
	return nil
}

// Add appends a camera point in memory and flushes JSON + GeoJSON atomically to disk.
func (s *Store) Add(pt model.CameraPoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := make([]model.CameraPoint, len(s.points)+1)
	copy(next, s.points)
	next[len(s.points)] = pt

	if err := s.persistLocked(next); err != nil {
		return err
	}
	s.points = next
	return nil
}

// DeleteByID deletes a camera point by ID and persists updated files.
func (s *Store) DeleteByID(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	idx := -1
	for i, p := range s.points {
		if p.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, nil
	}

	next := make([]model.CameraPoint, 0, len(s.points)-1)
	next = append(next, s.points[:idx]...)
	next = append(next, s.points[idx+1:]...)

	if err := s.persistLocked(next); err != nil {
		return false, err
	}
	s.points = next
	return true, nil
}

// UndoLast removes the most recently added camera point, if any.
func (s *Store) UndoLast() (*model.CameraPoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.points) == 0 {
		return nil, nil
	}
	last := s.points[len(s.points)-1]
	next := make([]model.CameraPoint, len(s.points)-1)
	copy(next, s.points[:len(s.points)-1])

	if err := s.persistLocked(next); err != nil {
		return nil, err
	}
	s.points = next
	return &last, nil
}

// All returns a snapshot copy of all recorded camera points.
func (s *Store) All() []model.CameraPoint {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]model.CameraPoint, len(s.points))
	copy(out, s.points)
	return out
}

// TypeCounts summarizes stored point counts overall and by camera type.
type TypeCounts struct {
	Total   int
	Marking int
	Speed   int
	DPS     int
	Parking int
}

// Counts returns total and per-type stored point counts.
func (s *Store) Counts() TypeCounts {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var counts TypeCounts
	counts.Total = len(s.points)
	for _, p := range s.points {
		switch p.Type {
		case model.CameraMarking:
			counts.Marking++
		case model.CameraSpeed:
			counts.Speed++
		case model.CameraDPS:
			counts.DPS++
		case model.CameraParking:
			counts.Parking++
		}
	}
	return counts
}

// GeoJSONBytes returns the current FeatureCollection formatted as indented JSON.
func (s *Store) GeoJSONBytes() ([]byte, error) {
	pts := s.All()
	return model.BuildGeoJSON(pts)
}

// SpeedCamBytes returns the current camera list formatted as iGO/Navitel speedcam.txt.
func (s *Store) SpeedCamBytes() []byte {
	pts := s.All()
	return model.BuildSpeedCamTXT(pts, 60)
}

func (s *Store) persistLocked(pts []model.CameraPoint) error {
	jsonData, err := json.MarshalIndent(pts, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal cameras json: %w", err)
	}
	geoData, err := model.BuildGeoJSON(pts)
	if err != nil {
		return fmt.Errorf("marshal cameras geojson: %w", err)
	}
	speedCamData := model.BuildSpeedCamTXT(pts, 60)

	jsonPath, geoPath, speedCamPath := s.Paths()
	if err := writeAtomic(jsonPath, jsonData); err != nil {
		return err
	}
	if err := writeAtomic(geoPath, geoData); err != nil {
		return err
	}
	if err := writeAtomic(speedCamPath, speedCamData); err != nil {
		return err
	}
	return nil
}

func writeAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", target, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", tmpName, target, err)
	}
	cleanup = false
	return nil
}
