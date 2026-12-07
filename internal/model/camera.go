package model

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

// CameraType defines the road camera enforcement type.
type CameraType string

const (
	CameraMarking CameraType = "marking"
	CameraSpeed   CameraType = "speed"
	CameraDPS     CameraType = "dps"
	CameraParking CameraType = "parking"
)

// LabelRU returns a human-readable Russian title for the camera type.
func (t CameraType) LabelRU() string {
	switch t {
	case CameraMarking:
		return "Камера на разметку"
	case CameraSpeed:
		return "Камера на скорость"
	case CameraDPS:
		return "Пост ДПС"
	case CameraParking:
		return "Камера на парковку"
	default:
		return string(t)
	}
}

// ShortLabelRU returns a compact Russian label for status banners and lists.
func (t CameraType) ShortLabelRU() string {
	switch t {
	case CameraMarking:
		return "Разметка"
	case CameraSpeed:
		return "Скорость"
	case CameraDPS:
		return "Пост ДПС"
	case CameraParking:
		return "Парковка"
	default:
		return string(t)
	}
}

// SensorSnapshot represents the latest GPS and compass state from CoreLocation or desktop stub.
type SensorSnapshot struct {
	Latitude            float64
	Longitude           float64
	HorizontalAccuracyM float64
	TrueHeading         float64 // 0..360, <0 if unavailable
	MagneticHeading     float64 // 0..360
	HeadingAccuracy     float64 // <0 if invalid/uncalibrated
	GPSCourse           float64 // <0 if unavailable
	HasLocation         bool
	HasHeading          bool
	HeadingAvailable    bool
	AuthStatus          string
	LastError           string
	UpdatedAt           time.Time
}

// EffectiveHeading returns the best available compass azimuth (preferring true north) and its source.
func (s SensorSnapshot) EffectiveHeading() (float64, string) {
	if !s.HasHeading || s.HeadingAccuracy < 0 {
		return 0, "unavailable"
	}
	if s.TrueHeading >= 0 {
		return NormalizeDegrees(s.TrueHeading), "true"
	}
	if s.MagneticHeading >= 0 {
		return NormalizeDegrees(s.MagneticHeading), "magnetic"
	}
	return 0, "unavailable"
}

// CameraPoint represents a single logged road camera location and look direction.
type CameraPoint struct {
	ID                  string     `json:"id"`
	Type                CameraType `json:"type"`
	Latitude            float64    `json:"latitude"`
	Longitude           float64    `json:"longitude"`
	HorizontalAccuracyM float64    `json:"horizontal_accuracy_m"`
	CameraAzimuthDeg    float64    `json:"camera_azimuth_deg"`
	HeadingSource       string     `json:"heading_source"`
	HeadingAccuracyDeg  float64    `json:"heading_accuracy_deg"`
	CreatedAt           time.Time  `json:"created_at"`
}

// NewCameraID generates a chronologically sortable unique identifier for a camera point.
func NewCameraID(now time.Time) string {
	var b [3]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("cam-%d", now.UTC().UnixNano())
	}
	return fmt.Sprintf("cam-%s-%s", now.UTC().Format("20060102T150405"), hex.EncodeToString(b[:]))
}

// NormalizeDegrees wraps an angle in degrees into [0, 360).
func NormalizeDegrees(deg float64) float64 {
	if math.IsNaN(deg) || math.IsInf(deg, 0) {
		return 0
	}
	m := math.Mod(deg, 360.0)
	if m < 0 {
		m += 360.0
	}
	// Guard against floating-point -0 or rounding to 360.
	if m >= 360.0 || m == 0 {
		return 0
	}
	return m
}

var cardinalsRU = [8]string{"С", "СВ", "В", "ЮВ", "Ю", "ЮЗ", "З", "СЗ"}

// CardinalRU maps an azimuth in degrees [0, 360) to an 8-point Russian compass direction.
func CardinalRU(deg float64) string {
	n := NormalizeDegrees(deg)
	idx := int(math.Floor((n+22.5)/45.0)) % 8
	return cardinalsRU[idx]
}

const (
	TileSize       = 256.0
	MaxMercatorLat = 85.05112878
)

// ClampLat restricts latitude to Web Mercator projection bounds.
func ClampLat(lat float64) float64 {
	if lat > MaxMercatorLat {
		return MaxMercatorLat
	}
	if lat < -MaxMercatorLat {
		return -MaxMercatorLat
	}
	return lat
}

// NormalizeLon wraps longitude into [-180, 180].
func NormalizeLon(lon float64) float64 {
	if lon >= -180 && lon <= 180 {
		return lon
	}
	m := math.Mod(lon+180.0, 360.0)
	if m < 0 {
		m += 360.0
	}
	return m - 180.0
}

// LatLonToWorldPixel converts WGS84 coordinates to Web Mercator pixel coordinates at the given zoom.
func LatLonToWorldPixel(lat, lon float64, zoom int) (px, py float64) {
	worldSize := TileSize * math.Exp2(float64(zoom))
	cLat := ClampLat(lat)
	nLon := NormalizeLon(lon)

	px = (nLon + 180.0) / 360.0 * worldSize
	latRad := cLat * math.Pi / 180.0
	sinLat := math.Sin(latRad)
	// Standard Web Mercator projection bounded by MaxMercatorLat.
	py = (0.5 - math.Log((1+sinLat)/(1-sinLat))/(4.0*math.Pi)) * worldSize
	return px, py
}

// WorldPixelToLatLon converts Web Mercator pixel coordinates at the given zoom back to WGS84.
func WorldPixelToLatLon(px, py float64, zoom int) (lat, lon float64) {
	worldSize := TileSize * math.Exp2(float64(zoom))
	lon = NormalizeLon(px/worldSize*360.0 - 180.0)
	n := math.Pi - 2.0*math.Pi*py/worldSize
	lat = 180.0 / math.Pi * math.Atan(0.5*(math.Exp(n)-math.Exp(-n)))
	return lat, lon
}

// LatLonToTile returns the XYZ slippy map tile indices containing the given coordinate at zoom.
func LatLonToTile(lat, lon float64, zoom int) (tx, ty int) {
	px, py := LatLonToWorldPixel(lat, lon, zoom)
	maxIdx := (1 << zoom) - 1
	tx = int(math.Floor(px / TileSize))
	ty = int(math.Floor(py / TileSize))
	if tx < 0 {
		tx = 0
	} else if tx > maxIdx {
		tx = maxIdx
	}
	if ty < 0 {
		ty = 0
	} else if ty > maxIdx {
		ty = maxIdx
	}
	return tx, ty
}

// MetersPerPixel returns ground resolution in meters per CSS/logical pixel at the given latitude and zoom.
func MetersPerPixel(lat float64, zoom int) float64 {
	return 156543.03392 * math.Cos(ClampLat(lat)*math.Pi/180.0) / math.Exp2(float64(zoom))
}

type geoJSONCollection struct {
	Type     string           `json:"type"`
	Features []geoJSONFeature `json:"features"`
}

type geoJSONFeature struct {
	Type       string            `json:"type"`
	Geometry   geoJSONGeometry   `json:"geometry"`
	Properties geoJSONProperties `json:"properties"`
}

type geoJSONGeometry struct {
	Type        string     `json:"type"`
	Coordinates [2]float64 `json:"coordinates"`
}

type geoJSONProperties struct {
	ID                  string     `json:"id"`
	CameraType          CameraType `json:"camera_type"`
	Label               string     `json:"label"`
	AzimuthDeg          float64    `json:"azimuth_deg"`
	Cardinal            string     `json:"cardinal"`
	HeadingSource       string     `json:"heading_source"`
	HeadingAccuracyDeg  float64    `json:"heading_accuracy_deg"`
	HorizontalAccuracyM float64    `json:"horizontal_accuracy_m"`
	CreatedAt           string     `json:"created_at"`
}

// BuildGeoJSON serializes camera points into a standard GeoJSON FeatureCollection ([lon, lat]).
func BuildGeoJSON(points []CameraPoint) ([]byte, error) {
	features := make([]geoJSONFeature, 0, len(points))
	for _, p := range points {
		az := math.Round(NormalizeDegrees(p.CameraAzimuthDeg)*10) / 10
		features = append(features, geoJSONFeature{
			Type: "Feature",
			Geometry: geoJSONGeometry{
				Type:        "Point",
				Coordinates: [2]float64{p.Longitude, p.Latitude},
			},
			Properties: geoJSONProperties{
				ID:                  p.ID,
				CameraType:          p.Type,
				Label:               p.Type.LabelRU(),
				AzimuthDeg:          az,
				Cardinal:            CardinalRU(az),
				HeadingSource:       p.HeadingSource,
				HeadingAccuracyDeg:  p.HeadingAccuracyDeg,
				HorizontalAccuracyM: p.HorizontalAccuracyM,
				CreatedAt:           p.CreatedAt.UTC().Format(time.RFC3339),
			},
		})
	}
	col := geoJSONCollection{
		Type:     "FeatureCollection",
		Features: features,
	}
	return json.MarshalIndent(col, "", "  ")
}

// BuildSpeedCamTXT serializes camera points into the iGO/Navitel/7Ways speedcam.txt CSV format:
// IDX,X,Y,TYPE,SPEED,DIRTYPE,DIRECTION
func BuildSpeedCamTXT(points []CameraPoint, defaultSpeedKMH int) []byte {
	if defaultSpeedKMH <= 0 {
		defaultSpeedKMH = 60
	}
	var b strings.Builder
	b.WriteString("IDX,X,Y,TYPE,SPEED,DIRTYPE,DIRECTION\n")
	for i, p := range points {
		// Standard iGO/Navitel/7Ways type codes: 1=speed, 3=red-light/marking, 5=mobile/DPS post, 7=lane/parking.
		camType := 1
		speed := defaultSpeedKMH
		switch p.Type {
		case CameraMarking:
			camType = 3
			speed = 0
		case CameraDPS:
			camType = 5
			speed = 0
		case CameraParking:
			camType = 7
			speed = 0
		}
		dirType := 1
		dir := int(math.Round(NormalizeDegrees(p.CameraAzimuthDeg))) % 360
		if p.HeadingSource == "unavailable" {
			dirType = 0
			dir = 0
		}
		fmt.Fprintf(&b, "%d,%.6f,%.6f,%d,%d,%d,%d\n",
			i+1,
			p.Longitude,
			p.Latitude,
			camType,
			speed,
			dirType,
			dir,
		)
	}
	return []byte(b.String())
}

const earthRadiusMeters = 6371000.0

// HaversineMeters returns the great-circle distance in meters between two WGS84 points.
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	phi1 := lat1 * math.Pi / 180.0
	phi2 := lat2 * math.Pi / 180.0
	dPhi := (lat2 - lat1) * math.Pi / 180.0
	dLambda := (lon2 - lon1) * math.Pi / 180.0

	a := math.Sin(dPhi/2)*math.Sin(dPhi/2) +
		math.Cos(phi1)*math.Cos(phi2)*math.Sin(dLambda/2)*math.Sin(dLambda/2)
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusMeters * c
}

// BearingDegrees returns the initial compass azimuth in [0, 360) from point 1 to point 2.
func BearingDegrees(lat1, lon1, lat2, lon2 float64) float64 {
	phi1 := lat1 * math.Pi / 180.0
	phi2 := lat2 * math.Pi / 180.0
	dLambda := (lon2 - lon1) * math.Pi / 180.0

	y := math.Sin(dLambda) * math.Cos(phi2)
	x := math.Cos(phi1)*math.Sin(phi2) - math.Sin(phi1)*math.Cos(phi2)*math.Cos(dLambda)
	return NormalizeDegrees(math.Atan2(y, x) * 180.0 / math.Pi)
}

// AngleDiffDegrees returns the shortest angular separation between two azimuths in [0, 180].
func AngleDiffDegrees(a, b float64) float64 {
	diff := math.Abs(NormalizeDegrees(a) - NormalizeDegrees(b))
	if diff > 180.0 {
		diff = 360.0 - diff
	}
	return diff
}
