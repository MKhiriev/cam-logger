package ui

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/rasul/cam-logger/internal/alert"
	"github.com/rasul/cam-logger/internal/model"
	"github.com/rasul/cam-logger/internal/sensor"
	"github.com/rasul/cam-logger/internal/storage"
	"github.com/rasul/cam-logger/internal/tiles"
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

func findButtons(obj fyne.CanvasObject, out map[string]*widget.Button) {
	switch v := obj.(type) {
	case *widget.Button:
		out[v.Text] = v
	case *fyne.Container:
		for _, child := range v.Objects {
			findButtons(child, out)
		}
	case *container.ThemeOverride:
		findButtons(v.Content, out)
	}
}

func TestControllerFourButtonsLayoutAndRecording(t *testing.T) {
	a := test.NewApp()
	a.Settings().SetTheme(theme.DefaultTheme())
	t.Cleanup(func() {
		a.Settings().SetTheme(test.Theme())
	})

	rootDir := t.TempDir()
	st, err := storage.NewStore(rootDir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	cache, err := tiles.NewCache(tiles.Options{RootDir: rootDir})
	if err != nil {
		t.Fatalf("NewCache: %v", err)
	}
	cache.SetOfflineOnly(true)

	win := a.NewWindow("CamLogger")
	win.Resize(fyne.NewSize(390, 800))

	c := &Controller{
		app:      a,
		window:   win,
		store:    st,
		cache:    cache,
		sensor:   sensor.NewManager(),
		detector: alert.NewDetector(alert.DefaultConfig()),
		mapV:     NewMapView(cache),
	}
	c.sensor.Start(win)
	defer c.sensor.Stop()

	c.buildUI()

	minSize := win.Content().MinSize()
	t.Logf("Root MinSize with DefaultTheme: %+v", minSize)
	if minSize.Width > 390 {
		t.Fatalf("root MinSize width %.1f exceeds iPhone 13 width 390", minSize.Width)
	}

	buttons := make(map[string]*widget.Button)
	findButtons(win.Content(), buttons)

	wantLabels := []string{
		"Камера на разметку",
		"Камера на скорость",
		"Пост ДПС",
		"Камера на парковку",
	}
	for _, label := range wantLabels {
		btn, ok := buttons[label]
		if !ok {
			t.Fatalf("missing button %q", label)
		}
		// Reset debounce so consecutive taps record reliably in test.
		c.tapMu.Lock()
		c.lastTap = time.Time{}
		c.tapMu.Unlock()

		test.Tap(btn)
	}

	// Verify the buttons meet the 64dp minimum touch target height after layout
	// and use the matching map marker colors.
	win.Content().Resize(fyne.NewSize(390, 800))
	wantColors := map[string]color.RGBA{
		"Камера на разметку": colorMarking,
		"Камера на скорость": colorSpeed,
		"Пост ДПС":           colorDPS,
		"Камера на парковку": colorParking,
	}
	for _, label := range wantLabels {
		btn := buttons[label]
		if h := btn.Size().Height; h < 64 {
			t.Fatalf("button %q height %.1f < 64dp", label, h)
		}
		if got := btn.Theme().Color(theme.ColorNamePrimary, theme.VariantLight); got != wantColors[label] {
			t.Fatalf("button %q primary color = %+v, want %+v", label, got, wantColors[label])
		}
	}

	counts := st.Counts()
	if counts.Total != 4 || counts.Marking != 1 || counts.Speed != 1 || counts.DPS != 1 || counts.Parking != 1 {
		t.Fatalf("unexpected recorded counts after tapping 4 buttons: %+v", counts)
	}
	if c.listBtn.Text != "Точки: 4" {
		t.Fatalf("unexpected list button label: %q", c.listBtn.Text)
	}
	if !strings.Contains(c.statusLabel.Text, model.CameraParking.ShortLabelRU()) {
		t.Fatalf("expected status label for last tapped button, got %q", c.statusLabel.Text)
	}
}
