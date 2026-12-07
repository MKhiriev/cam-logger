package ui

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/driver/mobile"
	"fyne.io/fyne/v2/widget"

	"github.com/rasul/cam-logger/internal/model"
	"github.com/rasul/cam-logger/internal/tiles"
)

const (
	minMapZoom      = 14
	maxMapZoom      = 19
	defaultMapZoom  = 17
	markerHitRadius = 28.0 // logical dp touch radius for iPhone 13
	minPinchSpanDP  = 12.0 // ignore sub-12dp two-finger noise to avoid unstable zoom spikes
	scrollZoomScale = 0.015
)

var (
	colorMapBg        = color.RGBA{R: 239, G: 236, B: 229, A: 255}
	colorMapGrid      = color.RGBA{R: 215, G: 210, B: 200, A: 255}
	colorUserDot      = color.RGBA{R: 26, G: 115, B: 232, A: 255}
	colorUserAccuracy = color.RGBA{R: 26, G: 115, B: 232, A: 38}
	colorUserCone     = color.RGBA{R: 26, G: 115, B: 232, A: 85}
	colorMarking      = color.RGBA{R: 217, G: 119, B: 6, A: 255}
	colorMarkingCone  = color.RGBA{R: 217, G: 119, B: 6, A: 110}
	colorSpeed        = color.RGBA{R: 220, G: 38, B: 38, A: 255}
	colorSpeedCone    = color.RGBA{R: 220, G: 38, B: 38, A: 110}
	colorDPS          = color.RGBA{R: 30, G: 58, B: 138, A: 255}
	colorDPSCone      = color.RGBA{R: 30, G: 58, B: 138, A: 110}
	colorParking      = color.RGBA{R: 14, G: 116, B: 144, A: 255}
	colorParkingCone  = color.RGBA{R: 14, G: 116, B: 144, A: 110}
	colorSelectedHalo = color.RGBA{R: 14, G: 165, B: 233, A: 220}
	colorWhite        = color.RGBA{R: 255, G: 255, B: 255, A: 255}
	colorArrowLine    = color.RGBA{R: 30, G: 41, B: 59, A: 230}
)

var (
	_ fyne.Draggable   = (*MapView)(nil)
	_ fyne.Tappable    = (*MapView)(nil)
	_ fyne.Scrollable  = (*MapView)(nil)
	_ mobile.Touchable = (*MapView)(nil)
	_ mobile.Movable   = (*MapView)(nil)
)

// MapView is a touch-interactive offline-cached tile map showing GPS position,
// live phone azimuth cone, and logged road cameras with directional FOV sectors.
type MapView struct {
	widget.BaseWidget

	cache *tiles.Cache

	mu          sync.RWMutex
	centerLat   float64
	centerLon   float64
	zoomFloat   float64
	followGPS   bool
	snap        model.SensorSnapshot
	points      []model.CameraPoint
	selectedID  string
	logicalSize fyne.Size

	hasTouchInput         bool
	touches               map[int]fyne.Position
	pinchInGesture        bool
	pinchAnchorValid      bool
	prevPinchMid          fyne.Position
	prevPinchDist         float64
	suppressNextTap       bool
	inFyneDrag            bool
	staleDragEnds         int
	suppressDragUntilMove bool

	onMarkerTap func(model.CameraPoint)
	onState     func(follow bool, zoom int)
}

// NewMapView creates a MapView backed by the given persistent tile cache.
func NewMapView(cache *tiles.Cache) *MapView {
	m := &MapView{
		cache:       cache,
		centerLat:   55.7558,
		centerLon:   37.6173,
		zoomFloat:   float64(defaultMapZoom),
		followGPS:   true,
		logicalSize: fyne.NewSize(360, 360),
		touches:     make(map[int]fyne.Position),
	}
	m.ExtendBaseWidget(m)
	return m
}

// SetCallbacks wires marker tap and viewport state callbacks.
func (m *MapView) SetCallbacks(onMarkerTap func(model.CameraPoint), onState func(follow bool, zoom int)) {
	m.mu.Lock()
	m.onMarkerTap = onMarkerTap
	m.onState = onState
	m.mu.Unlock()
}

// SetSnapshot updates the current GPS/compass state and centers map if followGPS is active.
func (m *MapView) SetSnapshot(snap model.SensorSnapshot) {
	m.mu.Lock()
	m.snap = snap
	if m.followGPS && snap.HasLocation {
		m.centerLat = snap.Latitude
		m.centerLon = snap.Longitude
	}
	m.mu.Unlock()
	m.Refresh()
}

// SetPoints replaces the rendered list of logged cameras.
func (m *MapView) SetPoints(points []model.CameraPoint) {
	cp := make([]model.CameraPoint, len(points))
	copy(cp, points)

	m.mu.Lock()
	m.points = cp
	m.mu.Unlock()
	m.Refresh()
}

// SetSelectedID highlights a camera marker on the map.
func (m *MapView) SetSelectedID(id string) {
	m.mu.Lock()
	m.selectedID = id
	m.mu.Unlock()
	m.Refresh()
}

// CenterOnGPS enables auto-follow and jumps to the latest GPS fix.
func (m *MapView) CenterOnGPS() {
	m.mu.Lock()
	m.followGPS = true
	if m.snap.HasLocation {
		m.centerLat = m.snap.Latitude
		m.centerLon = m.snap.Longitude
	}
	zoom := clampZoomInt(int(math.Round(m.zoomFloat)))
	cb := m.onState
	m.mu.Unlock()

	if cb != nil {
		cb(true, zoom)
	}
	m.Refresh()
}

// PanTo centers the map on arbitrary coordinates and disables auto-follow.
func (m *MapView) PanTo(lat, lon float64) {
	m.mu.Lock()
	m.followGPS = false
	m.centerLat = model.ClampLat(lat)
	m.centerLon = model.NormalizeLon(lon)
	zoom := clampZoomInt(int(math.Round(m.zoomFloat)))
	cb := m.onState
	m.mu.Unlock()

	if cb != nil {
		cb(false, zoom)
	}
	m.Refresh()
}

// ZoomDelta adjusts map zoom within [minMapZoom, maxMapZoom].
func (m *MapView) ZoomDelta(delta int) {
	m.mu.Lock()
	next := clampZoomFloat(math.Round(m.zoomFloat) + float64(delta))
	changed := math.Abs(next-m.zoomFloat) > 1e-9
	m.zoomFloat = next
	follow := m.followGPS
	reportZoom := clampZoomInt(int(math.Round(next)))
	cb := m.onState
	m.mu.Unlock()

	if changed {
		if cb != nil {
			cb(follow, reportZoom)
		}
		m.Refresh()
	}
}

// Viewport returns current map center, zoom, and follow state.
func (m *MapView) Viewport() (lat, lon float64, zoom int, follow bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.centerLat, m.centerLon, clampZoomInt(int(math.Round(m.zoomFloat))), m.followGPS
}

// Dragged implements fyne.Draggable to pan the map manually.
func (m *MapView) Dragged(ev *fyne.DragEvent) {
	m.mu.Lock()
	if m.hasTouchInput && (m.pinchInGesture || len(m.touches) >= 2 || m.suppressDragUntilMove) {
		m.mu.Unlock()
		return
	}
	m.inFyneDrag = true

	tileZoom, zoomFactor := zoomParts(m.zoomFloat)
	px, py := model.LatLonToWorldPixel(m.centerLat, m.centerLon, tileZoom)
	px -= float64(ev.Dragged.DX) / zoomFactor
	py -= float64(ev.Dragged.DY) / zoomFactor
	worldMax := model.TileSize * math.Exp2(float64(tileZoom))
	if py < 0 {
		py = 0
	} else if py > worldMax {
		py = worldMax
	}
	m.centerLat, m.centerLon = model.WorldPixelToLatLon(px, py, tileZoom)
	wasFollow := m.followGPS
	m.followGPS = false
	zoom := clampZoomInt(int(math.Round(m.zoomFloat)))
	cb := m.onState
	m.mu.Unlock()

	if wasFollow && cb != nil {
		cb(false, zoom)
	}
	m.Refresh()
}

// DragEnd implements fyne.Draggable.
func (m *MapView) DragEnd() {
	m.mu.Lock()
	if m.staleDragEnds > 0 {
		m.staleDragEnds--
		m.mu.Unlock()
		return
	}
	m.inFyneDrag = false
	if m.hasTouchInput {
		delete(m.touches, 0)
		m.pinchAnchorValid = false
		if len(m.touches) == 0 {
			m.pinchInGesture = false
			m.suppressDragUntilMove = false
		}
	}
	m.mu.Unlock()
}

// Scrolled implements fyne.Scrollable to zoom in/out smoothly around the pointer on desktop.
func (m *MapView) Scrolled(ev *fyne.ScrollEvent) {
	if ev == nil || ev.Scrolled.DY == 0 {
		return
	}
	m.mu.Lock()
	changed, follow, reportZoom, cb := m.applyZoomAroundLocked(
		m.zoomFloat+float64(ev.Scrolled.DY)*scrollZoomScale,
		ev.Position,
		ev.Position,
		true,
	)
	m.mu.Unlock()

	if cb != nil {
		cb(follow, reportZoom)
	}
	if changed {
		m.Refresh()
	}
}

// TouchDown implements mobile.Touchable to track multi-finger pinch gestures.
func (m *MapView) TouchDown(ev *mobile.TouchEvent) {
	if ev == nil {
		return
	}
	m.mu.Lock()
	m.hasTouchInput = true
	if ev.ID == 0 {
		if m.inFyneDrag {
			m.staleDragEnds++
			m.inFyneDrag = false
			m.suppressDragUntilMove = true
		} else {
			m.suppressDragUntilMove = false
		}
	}
	m.touches[ev.ID] = ev.Position
	if len(m.touches) >= 2 {
		m.pinchInGesture = true
		m.suppressNextTap = true
		if mid, dist, ok := twoTouchSpan(m.touches); ok && dist >= minPinchSpanDP {
			m.prevPinchMid = mid
			m.prevPinchDist = dist
			m.pinchAnchorValid = true
		} else {
			m.pinchAnchorValid = false
		}
	} else {
		m.suppressNextTap = false
		m.pinchAnchorValid = false
	}
	m.mu.Unlock()
}

// TouchMoved implements mobile.Movable to apply two-finger pinch zoom-in/zoom-out anchored at the midpoint.
func (m *MapView) TouchMoved(ev *mobile.TouchEvent) {
	if ev == nil {
		return
	}
	var (
		shouldNotify  bool
		follow        bool
		reportZoom    int
		cb            func(bool, int)
		shouldRefresh bool
	)

	m.mu.Lock()
	if _, ok := m.touches[ev.ID]; !ok {
		// On iOS, Fyne clears touchIDs on TypeEnd and reassigns a surviving finger to ID 0.
		clear(m.touches)
		m.touches[ev.ID] = ev.Position
		m.pinchAnchorValid = false
		m.suppressDragUntilMove = false
		m.mu.Unlock()
		return
	}
	if ev.ID == 0 {
		m.suppressDragUntilMove = false
	}
	m.touches[ev.ID] = ev.Position

	if len(m.touches) >= 2 {
		m.pinchInGesture = true
		m.suppressNextTap = true
		if mid, dist, ok := twoTouchSpan(m.touches); ok && dist >= minPinchSpanDP {
			if !m.pinchAnchorValid {
				m.prevPinchMid = mid
				m.prevPinchDist = dist
				m.pinchAnchorValid = true
			} else if ratio := dist / m.prevPinchDist; ratio < 0.4 || ratio > 2.5 {
				// Reject single-frame span jumps caused by touch ID reassignment.
				m.prevPinchMid = mid
				m.prevPinchDist = dist
			} else {
				changed, f, z, stateCb := m.applyZoomAroundLocked(m.zoomFloat+math.Log2(ratio), m.prevPinchMid, mid, true)
				m.prevPinchMid = mid
				m.prevPinchDist = dist
				if changed {
					shouldRefresh = true
					if stateCb != nil {
						shouldNotify = true
						follow = f
						reportZoom = z
						cb = stateCb
					}
				}
			}
		} else {
			m.pinchAnchorValid = false
		}
	}
	m.mu.Unlock()

	if shouldNotify && cb != nil {
		cb(follow, reportZoom)
	}
	if shouldRefresh {
		m.Refresh()
	}
}

// TouchUp implements mobile.Touchable.
func (m *MapView) TouchUp(ev *mobile.TouchEvent) {
	if ev == nil {
		return
	}
	m.endTouch(ev.ID)
}

// TouchCancel implements mobile.Touchable.
func (m *MapView) TouchCancel(ev *mobile.TouchEvent) {
	if ev == nil {
		return
	}
	m.endTouch(ev.ID)
}

func (m *MapView) endTouch(id int) {
	m.mu.Lock()
	if id == 0 && m.inFyneDrag {
		// Fyne skips TouchUp(0) while dragging; receiving TouchUp(0) means finger 0
		// already lifted and Darwin reassigned slot 0 to the remaining finger.
		clear(m.touches)
		m.inFyneDrag = false
		m.staleDragEnds++
	} else if _, ok := m.touches[id]; !ok {
		clear(m.touches)
	} else {
		delete(m.touches, id)
	}
	m.pinchAnchorValid = false
	if len(m.touches) == 0 {
		m.pinchInGesture = false
		m.suppressDragUntilMove = false
	}
	m.mu.Unlock()
}

func (m *MapView) applyZoomAroundLocked(nextZoom float64, oldAnchor, newAnchor fyne.Position, disableFollow bool) (changed bool, follow bool, reportZoom int, cb func(bool, int)) {
	nextZoom = clampZoomFloat(nextZoom)
	oldZoom := m.zoomFloat
	zoomChanged := math.Abs(nextZoom-oldZoom) > 1e-6
	panMoved := oldAnchor != newAnchor
	if !zoomChanged && !panMoved {
		return false, m.followGPS, clampZoomInt(int(math.Round(oldZoom))), nil
	}

	// Project through zoom 0 so anchor tracking stays exact across fractional zoom levels.
	oldScale := math.Exp2(oldZoom)
	newScale := math.Exp2(nextZoom)
	halfW := float64(m.logicalSize.Width) / 2.0
	halfH := float64(m.logicalSize.Height) / 2.0
	if halfW > 0 && halfH > 0 {
		cx0, cy0 := model.LatLonToWorldPixel(m.centerLat, m.centerLon, 0)
		anchorWX := cx0 + (float64(oldAnchor.X)-halfW)/oldScale
		anchorWY := cy0 + (float64(oldAnchor.Y)-halfH)/oldScale

		newCX0 := anchorWX - (float64(newAnchor.X)-halfW)/newScale
		newCY0 := anchorWY - (float64(newAnchor.Y)-halfH)/newScale
		if newCY0 < 0 {
			newCY0 = 0
		} else if newCY0 > model.TileSize {
			newCY0 = model.TileSize
		}
		m.centerLat, m.centerLon = model.WorldPixelToLatLon(newCX0, newCY0, 0)
	}

	m.zoomFloat = nextZoom
	wasFollow := m.followGPS
	if disableFollow {
		m.followGPS = false
	}
	newReportZoom := clampZoomInt(int(math.Round(nextZoom)))
	oldReportZoom := clampZoomInt(int(math.Round(oldZoom)))
	if (wasFollow && !m.followGPS) || newReportZoom != oldReportZoom {
		cb = m.onState
	}
	return true, m.followGPS, newReportZoom, cb
}

// Tapped implements fyne.Tappable to detect taps on logged camera markers.
func (m *MapView) Tapped(ev *fyne.PointEvent) {
	m.mu.Lock()
	suppress := m.suppressNextTap
	m.suppressNextTap = false
	m.mu.Unlock()
	if suppress {
		return
	}

	pt, ok := m.HitTestMarker(ev.Position)
	if !ok {
		m.SetSelectedID("")
		return
	}
	m.SetSelectedID(pt.ID)
	m.mu.RLock()
	cb := m.onMarkerTap
	m.mu.RUnlock()
	if cb != nil {
		cb(pt)
	}
}

// HitTestMarker finds the closest camera marker within touch radius of logical dp pos.
func (m *MapView) HitTestMarker(pos fyne.Position) (model.CameraPoint, bool) {
	m.mu.RLock()
	cLat, cLon, zoomFloat := m.centerLat, m.centerLon, m.zoomFloat
	size := m.logicalSize
	pts := make([]model.CameraPoint, len(m.points))
	copy(pts, m.points)
	m.mu.RUnlock()

	if size.Width <= 0 || size.Height <= 0 || len(pts) == 0 {
		return model.CameraPoint{}, false
	}

	tileZoom, zoomFactor := zoomParts(zoomFloat)
	cx, cy := model.LatLonToWorldPixel(cLat, cLon, tileZoom)
	halfW := float64(size.Width) / 2.0
	halfH := float64(size.Height) / 2.0

	bestDist := markerHitRadius + 0.001
	var best model.CameraPoint
	found := false

	for _, p := range pts {
		px, py := model.LatLonToWorldPixel(p.Latitude, p.Longitude, tileZoom)
		sx := halfW + (px-cx)*zoomFactor
		sy := halfH + (py-cy)*zoomFactor
		d := math.Hypot(float64(pos.X)-sx, float64(pos.Y)-sy)
		if d <= bestDist {
			bestDist = d
			best = p
			found = true
		}
	}
	return best, found
}

// CreateRenderer implements fyne.Widget.
func (m *MapView) CreateRenderer() fyne.WidgetRenderer {
	r := &mapRenderer{
		mapView: m,
	}
	r.raster = canvas.NewRaster(r.render)
	return r
}

type mapRenderer struct {
	mapView *MapView
	raster  *canvas.Raster

	bufMu sync.Mutex
	buf   *image.RGBA
}

func (r *mapRenderer) Layout(size fyne.Size) {
	r.mapView.mu.Lock()
	r.mapView.logicalSize = size
	r.mapView.mu.Unlock()
	r.raster.Resize(size)
}

func (r *mapRenderer) MinSize() fyne.Size {
	return fyne.NewSize(220, 220)
}

func (r *mapRenderer) Refresh() {
	r.raster.Refresh()
}

func (r *mapRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.raster}
}

func (r *mapRenderer) Destroy() {}

func (r *mapRenderer) render(w, h int) image.Image {
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}

	r.mapView.mu.RLock()
	cLat := r.mapView.centerLat
	cLon := r.mapView.centerLon
	zoomFloat := r.mapView.zoomFloat
	snap := r.mapView.snap
	selectedID := r.mapView.selectedID
	logicalW := float64(r.mapView.logicalSize.Width)
	logicalH := float64(r.mapView.logicalSize.Height)
	pts := make([]model.CameraPoint, len(r.mapView.points))
	copy(pts, r.mapView.points)
	r.mapView.mu.RUnlock()

	scale := 1.0
	if logicalW > 0 {
		scale = float64(w) / logicalW
		if scale < 1.0 {
			scale = 1.0
		} else if scale > 4.0 {
			scale = 4.0
		}
	}
	if logicalW <= 0 {
		logicalW = float64(w)
	}
	if logicalH <= 0 {
		logicalH = float64(h)
	}

	r.bufMu.Lock()
	defer r.bufMu.Unlock()

	if r.buf == nil || r.buf.Bounds().Dx() != w || r.buf.Bounds().Dy() != h {
		r.buf = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	buf := r.buf
	fillRect(buf, colorMapBg)

	tileZoom, zoomFactor := zoomParts(zoomFloat)
	effScale := scale * zoomFactor

	worldCX, worldCY := model.LatLonToWorldPixel(cLat, cLon, tileZoom)
	worldLeft := worldCX - float64(w)/(2.0*effScale)
	worldTop := worldCY - float64(h)/(2.0*effScale)
	worldRight := worldCX + float64(w)/(2.0*effScale)
	worldBottom := worldCY + float64(h)/(2.0*effScale)

	minTX := int(math.Floor(worldLeft / model.TileSize))
	maxTX := int(math.Floor(worldRight / model.TileSize))
	minTY := int(math.Floor(worldTop / model.TileSize))
	maxTY := int(math.Floor(worldBottom / model.TileSize))

	maxTileIdx := (1 << tileZoom) - 1
	for ty := minTY; ty <= maxTY; ty++ {
		if ty < 0 || ty > maxTileIdx {
			continue
		}
		for tx := minTX; tx <= maxTX; tx++ {
			dstX0 := int(math.Round((float64(tx)*model.TileSize - worldLeft) * effScale))
			dstY0 := int(math.Round((float64(ty)*model.TileSize - worldTop) * effScale))
			dstX1 := int(math.Round((float64(tx+1)*model.TileSize - worldLeft) * effScale))
			dstY1 := int(math.Round((float64(ty+1)*model.TileSize - worldTop) * effScale))

			if r.mapView.cache != nil {
				if tileImg, ok := r.mapView.cache.GetTile(tileZoom, tx, ty); ok {
					blitScaledTile(buf, tileImg, dstX0, dstY0, dstX1, dstY1)
					continue
				}
			}
			// Clean subtle tile grid placeholder while tile loads or in uncached offline zones.
			drawTileGridBox(buf, dstX0, dstY0, dstX1, dstY1, colorMapGrid)
		}
	}

	toScreen := func(lat, lon float64) (float64, float64) {
		px, py := model.LatLonToWorldPixel(lat, lon, tileZoom)
		sx := float64(w)/2.0 + (px-worldCX)*effScale
		sy := float64(h)/2.0 + (py-worldCY)*effScale
		return sx, sy
	}

	// Draw current GPS position, accuracy circle, and live YZ-plane heading cone.
	if snap.HasLocation {
		ux, uy := toScreen(snap.Latitude, snap.Longitude)
		mpp := model.MetersPerPixel(snap.Latitude, tileZoom) / zoomFactor
		if mpp > 0 && snap.HorizontalAccuracyM > 0 {
			accRadius := (snap.HorizontalAccuracyM / mpp) * scale
			if accRadius < 10*scale {
				accRadius = 10 * scale
			} else if accRadius > 75*scale {
				accRadius = 75 * scale
			}
			fillCircle(buf, ux, uy, accRadius, colorUserAccuracy)
		}
		if deg, src := snap.EffectiveHeading(); src != "unavailable" {
			fillWedge(buf, ux, uy, 46*scale, deg, 26.0, colorUserCone)
			dx, dy := azimuthVector(deg)
			drawThickLine(buf, ux, uy, ux+dx*34*scale, uy+dy*34*scale, 2.2*scale, colorUserDot)
		}
		fillCircle(buf, ux, uy, 8.5*scale, colorWhite)
		fillCircle(buf, ux, uy, 6.2*scale, colorUserDot)
	}

	// Draw all logged cameras and their look-direction cones.
	for _, p := range pts {
		mx, my := toScreen(p.Latitude, p.Longitude)
		// Skip markers far outside the viewport.
		if mx < -80*scale || mx > float64(w)+80*scale || my < -80*scale || my > float64(h)+80*scale {
			continue
		}

		dotColor, coneColor := markerColors(p.Type)

		if p.HeadingSource != "unavailable" {
			fillWedge(buf, mx, my, 40*scale, p.CameraAzimuthDeg, 28.0, coneColor)
			dx, dy := azimuthVector(p.CameraAzimuthDeg)
			drawThickLine(buf, mx, my, mx+dx*30*scale, my+dy*30*scale, 2.0*scale, colorArrowLine)
		}
		if p.ID == selectedID {
			fillCircle(buf, mx, my, 15.5*scale, colorSelectedHalo)
		}
		fillCircle(buf, mx, my, 9.5*scale, colorWhite)
		fillCircle(buf, mx, my, 7.2*scale, dotColor)
	}

	return buf
}

func clampZoomInt(z int) int {
	if z < minMapZoom {
		return minMapZoom
	}
	if z > maxMapZoom {
		return maxMapZoom
	}
	return z
}

func clampZoomFloat(z float64) float64 {
	if z < float64(minMapZoom) {
		return float64(minMapZoom)
	}
	if z > float64(maxMapZoom) {
		return float64(maxMapZoom)
	}
	return z
}

func zoomParts(zoomFloat float64) (tileZoom int, zoomFactor float64) {
	clamped := clampZoomFloat(zoomFloat)
	tileZoom = clampZoomInt(int(math.Round(clamped)))
	zoomFactor = math.Exp2(clamped - float64(tileZoom))
	return tileZoom, zoomFactor
}

func twoTouchSpan(touches map[int]fyne.Position) (mid fyne.Position, dist float64, ok bool) {
	if len(touches) < 2 {
		return fyne.Position{}, 0, false
	}
	idA, idB := math.MaxInt, math.MaxInt
	for id := range touches {
		if id < idA {
			idB = idA
			idA = id
		} else if id < idB {
			idB = id
		}
	}
	pA, pB := touches[idA], touches[idB]
	mid = fyne.NewPos((pA.X+pB.X)/2, (pA.Y+pB.Y)/2)
	dist = math.Hypot(float64(pB.X-pA.X), float64(pB.Y-pA.Y))
	return mid, dist, true
}

func markerColors(camType model.CameraType) (dot, cone color.RGBA) {
	switch camType {
	case model.CameraMarking:
		return colorMarking, colorMarkingCone
	case model.CameraDPS:
		return colorDPS, colorDPSCone
	case model.CameraParking:
		return colorParking, colorParkingCone
	default:
		return colorSpeed, colorSpeedCone
	}
}

func azimuthVector(deg float64) (dx, dy float64) {
	rad := model.NormalizeDegrees(deg) * math.Pi / 180.0
	return math.Sin(rad), -math.Cos(rad)
}

func fillRect(dst *image.RGBA, c color.RGBA) {
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
}

func drawTileGridBox(dst *image.RGBA, x0, y0, x1, y1 int, c color.RGBA) {
	b := dst.Bounds()
	if x0 >= b.Min.X && x0 < b.Max.X {
		ys := maxInt(y0, b.Min.Y)
		ye := minInt(y1, b.Max.Y)
		for y := ys; y < ye; y++ {
			dst.SetRGBA(x0, y, c)
		}
	}
	if y0 >= b.Min.Y && y0 < b.Max.Y {
		xs := maxInt(x0, b.Min.X)
		xe := minInt(x1, b.Max.X)
		for x := xs; x < xe; x++ {
			dst.SetRGBA(x, y0, c)
		}
	}
}

func blitScaledTile(dst *image.RGBA, src image.Image, x0, y0, x1, y1 int) {
	dstW := x1 - x0
	dstH := y1 - y0
	if dstW <= 0 || dstH <= 0 {
		return
	}
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	if srcW <= 0 || srcH <= 0 {
		return
	}

	b := dst.Bounds()
	cx0 := maxInt(x0, b.Min.X)
	cy0 := maxInt(y0, b.Min.Y)
	cx1 := minInt(x1, b.Max.X)
	cy1 := minInt(y1, b.Max.Y)
	if cx0 >= cx1 || cy0 >= cy1 {
		return
	}

	if dstW == srcW && dstH == srcH {
		draw.Draw(dst, image.Rect(cx0, cy0, cx1, cy1), src, image.Point{X: sb.Min.X + (cx0 - x0), Y: sb.Min.Y + (cy0 - y0)}, draw.Src)
		return
	}

	switch typed := src.(type) {
	case *image.NRGBA:
		for dy := cy0; dy < cy1; dy++ {
			sy := sb.Min.Y + ((dy - y0) * srcH / dstH)
			dstRow := dst.PixOffset(cx0, dy)
			srcRowBase := (sy - typed.Rect.Min.Y) * typed.Stride
			for dx := cx0; dx < cx1; dx++ {
				sx := sb.Min.X + ((dx - x0) * srcW / dstW)
				sp := srcRowBase + (sx-typed.Rect.Min.X)*4
				dst.Pix[dstRow+0] = typed.Pix[sp+0]
				dst.Pix[dstRow+1] = typed.Pix[sp+1]
				dst.Pix[dstRow+2] = typed.Pix[sp+2]
				dst.Pix[dstRow+3] = 255
				dstRow += 4
			}
		}
	case *image.RGBA:
		for dy := cy0; dy < cy1; dy++ {
			sy := sb.Min.Y + ((dy - y0) * srcH / dstH)
			dstRow := dst.PixOffset(cx0, dy)
			srcRowBase := (sy - typed.Rect.Min.Y) * typed.Stride
			for dx := cx0; dx < cx1; dx++ {
				sx := sb.Min.X + ((dx - x0) * srcW / dstW)
				sp := srcRowBase + (sx-typed.Rect.Min.X)*4
				dst.Pix[dstRow+0] = typed.Pix[sp+0]
				dst.Pix[dstRow+1] = typed.Pix[sp+1]
				dst.Pix[dstRow+2] = typed.Pix[sp+2]
				dst.Pix[dstRow+3] = 255
				dstRow += 4
			}
		}
	default:
		for dy := cy0; dy < cy1; dy++ {
			sy := sb.Min.Y + ((dy - y0) * srcH / dstH)
			for dx := cx0; dx < cx1; dx++ {
				sx := sb.Min.X + ((dx - x0) * srcW / dstW)
				r, g, bl, _ := src.At(sx, sy).RGBA()
				dst.SetRGBA(dx, dy, color.RGBA{
					R: uint8(r >> 8),
					G: uint8(g >> 8),
					B: uint8(bl >> 8),
					A: 255,
				})
			}
		}
	}
}

func fillCircle(dst *image.RGBA, cx, cy, r float64, c color.RGBA) {
	if r <= 0 {
		return
	}
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-r-1)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+r+1)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-r-1)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+r+1)))

	for y := y0; y <= y1; y++ {
		dy := float64(y) - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) - cx
			dist := math.Hypot(dx, dy)
			if dist <= r-0.5 {
				blendPixel(dst, x, y, c)
			} else if dist < r+0.5 {
				cov := r + 0.5 - dist
				blendPixel(dst, x, y, scaleAlpha(c, cov))
			}
		}
	}
}

func fillWedge(dst *image.RGBA, cx, cy, r, azimuthDeg, halfSpreadDeg float64, c color.RGBA) {
	if r <= 0 {
		return
	}
	b := dst.Bounds()
	x0 := maxInt(b.Min.X, int(math.Floor(cx-r-1)))
	x1 := minInt(b.Max.X-1, int(math.Ceil(cx+r+1)))
	y0 := maxInt(b.Min.Y, int(math.Floor(cy-r-1)))
	y1 := minInt(b.Max.Y-1, int(math.Ceil(cy+r+1)))

	centerRad := model.NormalizeDegrees(azimuthDeg) * math.Pi / 180.0
	ux, uy := math.Sin(centerRad), -math.Cos(centerRad)
	cosHalf := math.Cos(halfSpreadDeg * math.Pi / 180.0)

	for y := y0; y <= y1; y++ {
		dy := float64(y) - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) - cx
			dist := math.Hypot(dx, dy)
			if dist < 1.0 || dist > r {
				continue
			}
			dot := (dx*ux + dy*uy) / dist
			if dot >= cosHalf {
				// Gentle radial fade toward the outer edge of the FOV cone.
				fade := 1.0 - 0.55*(dist/r)
				blendPixel(dst, x, y, scaleAlpha(c, fade))
			}
		}
	}
}

func drawThickLine(dst *image.RGBA, x0, y0, x1, y1, thickness float64, c color.RGBA) {
	dist := math.Hypot(x1-x0, y1-y0)
	steps := int(math.Ceil(dist * 1.5))
	if steps < 1 {
		steps = 1
	}
	r := thickness / 2.0
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := x0 + (x1-x0)*t
		y := y0 + (y1-y0)*t
		fillCircle(dst, x, y, r, c)
	}
}

func scaleAlpha(c color.RGBA, factor float64) color.RGBA {
	if factor <= 0 {
		return color.RGBA{}
	}
	if factor >= 1 {
		return c
	}
	return color.RGBA{
		R: c.R,
		G: c.G,
		B: c.B,
		A: uint8(float64(c.A) * factor),
	}
}

func blendPixel(dst *image.RGBA, x, y int, src color.RGBA) {
	if src.A == 0 {
		return
	}
	off := dst.PixOffset(x, y)
	if src.A == 255 {
		dst.Pix[off+0] = src.R
		dst.Pix[off+1] = src.G
		dst.Pix[off+2] = src.B
		dst.Pix[off+3] = 255
		return
	}
	a := uint32(src.A)
	inv := 255 - a
	dst.Pix[off+0] = uint8((uint32(src.R)*a + uint32(dst.Pix[off+0])*inv) / 255)
	dst.Pix[off+1] = uint8((uint32(src.G)*a + uint32(dst.Pix[off+1])*inv) / 255)
	dst.Pix[off+2] = uint8((uint32(src.B)*a + uint32(dst.Pix[off+2])*inv) / 255)
	dst.Pix[off+3] = 255
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
