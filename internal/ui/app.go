package ui

import (
	"context"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/rasul/cam-logger/internal/alert"
	"github.com/rasul/cam-logger/internal/model"
	"github.com/rasul/cam-logger/internal/sensor"
	"github.com/rasul/cam-logger/internal/storage"
	"github.com/rasul/cam-logger/internal/tiles"
)

const tapDebounce = 400 * time.Millisecond

// Controller coordinates UI widgets, sensor state, persistent storage, driver alerts, and tile cache.
type Controller struct {
	app      fyne.App
	window   fyne.Window
	store    *storage.Store
	cache    *tiles.Cache
	sensor   *sensor.Manager
	detector *alert.Detector
	mapV     *MapView

	gpsLabel     *widget.Label
	headingLabel *widget.Label
	statusLabel  *widget.Label
	offlineBtn   *widget.Button
	driverBtn    *widget.Button
	listBtn      *widget.Button
	centerBtn    *widget.Button

	driverMode atomic.Bool
	tapMu      sync.Mutex
	lastTap    time.Time
}

// ResolveStorageDir picks Fyne's app storage directory (iOS Documents/) with a safe OS fallback.
func ResolveStorageDir(a fyne.App) (string, error) {
	if root := a.Storage().RootURI(); root != nil && root.Scheme() == "file" && root.Path() != "" {
		if err := os.MkdirAll(root.Path(), 0o755); err == nil {
			return root.Path(), nil
		}
	}
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cfg, "CamLogger")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// Start initializes the main application window and starts GPS/compass sensors.
func Start(a fyne.App) error {
	rootDir, err := ResolveStorageDir(a)
	if err != nil {
		return err
	}

	store, err := storage.NewStore(rootDir)
	if err != nil {
		return err
	}

	cache, err := tiles.NewCache(tiles.Options{
		RootDir: rootDir,
	})
	if err != nil {
		return err
	}

	win := a.NewWindow("CamLogger")
	win.Resize(fyne.NewSize(390, 800))

	c := &Controller{
		app:      a,
		window:   win,
		store:    store,
		cache:    cache,
		sensor:   sensor.NewManager(),
		detector: alert.NewDetector(alert.DefaultConfig()),
		mapV:     NewMapView(cache),
	}

	cache.SetOnLoaded(func() {
		fyne.Do(func() {
			c.mapV.Refresh()
		})
	})

	c.buildUI()

	c.sensor.Subscribe(func(snap model.SensorSnapshot) {
		alertMsg := c.evaluateDriverAlerts(snap)
		fyne.Do(func() {
			c.onSensorUpdate(snap)
			if alertMsg != "" {
				c.statusLabel.SetText(alertMsg)
			}
		})
	})

	win.SetOnClosed(func() {
		c.sensor.Stop()
	})

	win.Show()
	c.sensor.Start(win)
	return nil
}

func (c *Controller) buildUI() {
	c.gpsLabel = widget.NewLabel("GPS: поиск сигнала...")
	c.gpsLabel.TextStyle = fyne.TextStyle{Bold: true}

	c.headingLabel = widget.NewLabel("Азимут: —")
	c.headingLabel.TextStyle = fyne.TextStyle{Bold: true}

	c.statusLabel = widget.NewLabel("Направьте верх телефона вдоль взгляда камеры и нажмите кнопку.")
	c.statusLabel.Wrapping = fyne.TextWrapWord

	c.driverBtn = widget.NewButton("Водитель: ВЫКЛ", func() {
		c.toggleDriverMode()
	})
	c.driverBtn.Importance = widget.LowImportance

	c.offlineBtn = widget.NewButton("Офлайн: ВЫКЛ", func() {
		next := !c.cache.OfflineOnly()
		c.cache.SetOfflineOnly(next)
		if next {
			c.offlineBtn.SetText("Офлайн: ВКЛ")
			c.statusLabel.SetText("Режим офлайн: используются только сохранённые тайлы.")
		} else {
			c.offlineBtn.SetText("Офлайн: ВЫКЛ")
			c.statusLabel.SetText("Онлайн-подгрузка тайлов включена (кешируются навсегда).")
		}
		c.mapV.Refresh()
	})
	c.offlineBtn.Importance = widget.LowImportance

	c.listBtn = widget.NewButtonWithIcon("Точки: 0", theme.ListIcon(), func() {
		c.showPointsAndExportDialog()
	})
	c.listBtn.Importance = widget.LowImportance

	topTelemetry := container.NewGridWithColumns(2, c.gpsLabel, c.headingLabel)
	topActions := container.NewHBox(c.driverBtn, layout.NewSpacer(), c.offlineBtn, c.listBtn)
	topBar := container.NewVBox(
		topTelemetry,
		topActions,
		widget.NewSeparator(),
	)

	// Map preview + floating corner controls.
	zoomInBtn := widget.NewButtonWithIcon("", theme.ZoomInIcon(), func() {
		c.mapV.ZoomDelta(1)
	})
	zoomOutBtn := widget.NewButtonWithIcon("", theme.ZoomOutIcon(), func() {
		c.mapV.ZoomDelta(-1)
	})
	c.centerBtn = widget.NewButtonWithIcon("", theme.RadioButtonCheckedIcon(), func() {
		c.mapV.CenterOnGPS()
	})
	c.centerBtn.Importance = widget.HighImportance

	prefetchBtn := widget.NewButtonWithIcon("Кеш", theme.DownloadIcon(), func() {
		c.startPrefetchDialog()
	})

	cornerControls := container.NewBorder(
		nil,
		nil,
		nil,
		container.NewVBox(zoomInBtn, zoomOutBtn, c.centerBtn, prefetchBtn),
	)
	mapContainer := container.NewStack(c.mapV, cornerControls)

	c.mapV.SetPoints(c.store.All())
	c.mapV.SetCallbacks(
		func(pt model.CameraPoint) {
			c.showDeleteMarkerDialog(pt)
		},
		func(follow bool, _ int) {
			if follow {
				c.centerBtn.Importance = widget.HighImportance
			} else {
				c.centerBtn.Importance = widget.MediumImportance
			}
			c.centerBtn.Refresh()
		},
	)

	// Primary action buttons for one-handed walking capture, color-matched to map markers.
	markingBtn := makeColoredTallButton("Камера на разметку", colorMarking, func() {
		c.recordCamera(model.CameraMarking)
	})
	speedBtn := makeColoredTallButton("Камера на скорость", colorSpeed, func() {
		c.recordCamera(model.CameraSpeed)
	})
	dpsBtn := makeColoredTallButton("Пост ДПС", colorDPS, func() {
		c.recordCamera(model.CameraDPS)
	})
	parkingBtn := makeColoredTallButton("Камера на парковку", colorParking, func() {
		c.recordCamera(model.CameraParking)
	})

	actionsGrid := container.NewGridWithColumns(2,
		markingBtn,
		speedBtn,
		dpsBtn,
		parkingBtn,
	)

	bottomPanel := container.NewVBox(
		widget.NewSeparator(),
		c.statusLabel,
		actionsGrid,
	)

	c.refreshCounts()

	root := container.NewBorder(topBar, bottomPanel, nil, nil, mapContainer)
	c.window.SetContent(root)
}

type buttonColorTheme struct {
	fyne.Theme
	bg color.Color
	fg color.Color
}

func (t *buttonColorTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	switch n {
	case theme.ColorNamePrimary:
		return t.bg
	case theme.ColorNameForegroundOnPrimary:
		return t.fg
	}
	return t.Theme.Color(n, v)
}

func makeColoredTallButton(label string, bg color.Color, onTap func()) fyne.CanvasObject {
	btn := widget.NewButton(label, onTap)
	btn.Importance = widget.HighImportance
	// Enforce 64 dp touch height for one-handed walking taps on iPhone 13.
	spacer := canvas.NewRectangle(color.Transparent)
	spacer.SetMinSize(fyne.NewSize(0, 64))

	base := theme.Current()
	if base == nil {
		base = theme.DefaultTheme()
	}
	return container.NewThemeOverride(
		container.NewStack(spacer, btn),
		&buttonColorTheme{
			Theme: base,
			bg:    bg,
			fg:    colorWhite,
		},
	)
}

func (c *Controller) onSensorUpdate(snap model.SensorSnapshot) {
	c.mapV.SetSnapshot(snap)

	switch snap.AuthStatus {
	case "denied", "restricted":
		c.gpsLabel.SetText("GPS: доступ запрещён")
	default:
		if snap.HasLocation {
			c.gpsLabel.SetText(fmt.Sprintf("GPS: ±%.0f м", snap.HorizontalAccuracyM))
		} else if snap.LastError != "" {
			c.gpsLabel.SetText("GPS: ошибка сигнала")
		} else {
			c.gpsLabel.SetText("GPS: поиск...")
		}
	}

	if deg, src := snap.EffectiveHeading(); src != "unavailable" {
		suffix := ""
		if src == "magnetic" {
			suffix = " (магн.)"
		}
		c.headingLabel.SetText(fmt.Sprintf("Направление: %.0f° %s%s", deg, model.CardinalRU(deg), suffix))
	} else if !snap.HeadingAvailable {
		c.headingLabel.SetText("Компас: недоступен")
	} else {
		c.headingLabel.SetText("Компас: калибровка")
	}
}

func (c *Controller) recordCamera(camType model.CameraType) {
	c.tapMu.Lock()
	now := time.Now()
	if now.Sub(c.lastTap) < tapDebounce {
		c.tapMu.Unlock()
		return
	}
	c.lastTap = now
	c.tapMu.Unlock()

	snap := c.sensor.Latest()
	if !snap.HasLocation {
		c.statusLabel.SetText("Нет GPS-фикса — дождитесь точности GPS перед записью.")
		return
	}

	azDeg, hSrc := snap.EffectiveHeading()
	pt := model.CameraPoint{
		ID:                  model.NewCameraID(now),
		Type:                camType,
		Latitude:            snap.Latitude,
		Longitude:           snap.Longitude,
		HorizontalAccuracyM: snap.HorizontalAccuracyM,
		CameraAzimuthDeg:    azDeg,
		HeadingSource:       hSrc,
		HeadingAccuracyDeg:  snap.HeadingAccuracy,
		CreatedAt:           now.UTC(),
	}

	if err := c.store.Add(pt); err != nil {
		c.statusLabel.SetText(fmt.Sprintf("Ошибка записи: %v", err))
		return
	}

	c.sensor.HapticTap()
	c.mapV.SetPoints(c.store.All())
	c.mapV.SetSelectedID(pt.ID)
	c.refreshCounts()

	if hSrc == "unavailable" {
		c.statusLabel.SetText(fmt.Sprintf("✓ %s (±%.0f м), но компас не откалиброван!", camType.ShortLabelRU(), snap.HorizontalAccuracyM))
	} else {
		c.statusLabel.SetText(fmt.Sprintf("✓ %s · %.0f° %s · ±%.0f м", camType.ShortLabelRU(), azDeg, model.CardinalRU(azDeg), snap.HorizontalAccuracyM))
	}
}

func (c *Controller) refreshCounts() {
	counts := c.store.Counts()
	c.listBtn.SetText(fmt.Sprintf("Точки: %d", counts.Total))
}

func (c *Controller) toggleDriverMode() {
	next := !c.driverMode.Load()
	c.driverMode.Store(next)
	c.detector.Reset()
	c.sensor.SetDriverMode(next)

	if next {
		c.driverBtn.SetText("Водитель: ВКЛ")
		c.driverBtn.Importance = widget.SuccessImportance
		c.driverBtn.Refresh()
		c.statusLabel.SetText("Режим Водитель активен: голосовые предупреждения о камерах за 350 м (работает поверх навигатора).")
		c.sensor.SpeakAlert("Режим водитель включён")
	} else {
		c.driverBtn.SetText("Водитель: ВЫКЛ")
		c.driverBtn.Importance = widget.LowImportance
		c.driverBtn.Refresh()
		c.statusLabel.SetText("Режим Водитель выключен.")
	}
}

// evaluateDriverAlerts runs immediately on the CoreLocation thread so voice alerts fire
// even while Yandex Navigator is in the foreground or the iPhone screen is locked.
func (c *Controller) evaluateDriverAlerts(snap model.SensorSnapshot) string {
	if !c.driverMode.Load() {
		return ""
	}
	events := c.detector.Evaluate(snap, c.store.All(), time.Now())
	if len(events) == 0 {
		return ""
	}
	ev := events[0]
	c.sensor.HapticTap()
	c.sensor.SpeakAlert(ev.MessageRU)
	return "🚨 " + ev.MessageRU
}

func (c *Controller) showDeleteMarkerDialog(pt model.CameraPoint) {
	dirText := "неизвестно"
	if pt.HeadingSource != "unavailable" {
		dirText = fmt.Sprintf("%.0f° %s (%s)", pt.CameraAzimuthDeg, model.CardinalRU(pt.CameraAzimuthDeg), pt.HeadingSource)
	}
	info := widget.NewLabel(fmt.Sprintf(
		"Тип: %s\nКоординаты: %.6f, %.6f\nТочность GPS: ±%.1f м\nНаправление: %s\nВремя: %s",
		pt.Type.LabelRU(),
		pt.Latitude,
		pt.Longitude,
		pt.HorizontalAccuracyM,
		dirText,
		pt.CreatedAt.Local().Format("15:04:05 02.01.2006"),
	))
	info.Wrapping = fyne.TextWrapWord

	d := dialog.NewCustomConfirm(
		"Точка на карте",
		"Удалить точку",
		"Закрыть",
		info,
		func(confirm bool) {
			if !confirm {
				return
			}
			deleted, err := c.store.DeleteByID(pt.ID)
			if err != nil {
				c.statusLabel.SetText(fmt.Sprintf("Ошибка удаления: %v", err))
				return
			}
			if deleted {
				c.sensor.HapticTap()
				c.mapV.SetSelectedID("")
				c.mapV.SetPoints(c.store.All())
				c.refreshCounts()
				c.statusLabel.SetText(fmt.Sprintf("Удалена точка: %s", pt.Type.ShortLabelRU()))
			}
		},
		c.window,
	)
	d.SetConfirmImportance(widget.DangerImportance)
	d.Show()
}

func (c *Controller) startPrefetchDialog() {
	lat, lon, _, _ := c.mapV.Viewport()
	if snap := c.sensor.Latest(); snap.HasLocation {
		lat, lon = snap.Latitude, snap.Longitude
	}

	zooms := []int{15, 16, 17}
	keys := tiles.KeysForRadius(lat, lon, 1.2, zooms)
	msg := widget.NewLabel(fmt.Sprintf(
		"Загрузить тайлы карты вокруг (%.4f, %.4f) радиусом 1.2 км (зумы 15–17, до %d тайлов)?\n\nУже загруженные тайлы будут пропущены, а новые сохранятся навсегда в Documents/tiles.",
		lat, lon, len(keys),
	))
	msg.Wrapping = fyne.TextWrapWord

	dialog.ShowConfirm("Кешировать карту района", msg.Text, func(ok bool) {
		if !ok {
			return
		}
		if c.cache.OfflineOnly() {
			c.cache.SetOfflineOnly(false)
			c.offlineBtn.SetText("Офлайн: ВЫКЛ")
		}

		ctx, cancel := context.WithCancel(context.Background())
		progLabel := widget.NewLabel("Подготовка загрузки...")
		progBar := widget.NewProgressBar()

		progDlg := dialog.NewCustom("Загрузка карты", "Отмена", container.NewVBox(progLabel, progBar), c.window)
		progDlg.SetOnClosed(cancel)
		progDlg.Show()

		go func() {
			stats, err := c.cache.PrefetchArea(ctx, lat, lon, 1.2, zooms, 80*time.Millisecond, func(st tiles.PrefetchStats) {
				fyne.Do(func() {
					done := st.Downloaded + st.Skipped + st.Failed
					if st.Total > 0 {
						progBar.SetValue(float64(done) / float64(st.Total))
					}
					progLabel.SetText(fmt.Sprintf("Готово: %d / %d (новых: %d, в кеше: %d)", done, st.Total, st.Downloaded, st.Skipped))
				})
			})
			fyne.Do(func() {
				progDlg.Hide()
				c.mapV.Refresh()
				if err != nil {
					c.statusLabel.SetText("Загрузка тайлов прервана.")
					return
				}
				c.statusLabel.SetText(fmt.Sprintf("Кеш обновлён: новых %d, уже было %d, ошибок %d", stats.Downloaded, stats.Skipped, stats.Failed))
			})
		}()
	}, c.window)
}

func (c *Controller) showPointsAndExportDialog() {
	pts := c.store.All()
	jsonPath, geoPath, speedCamPath := c.store.Paths()

	summary := widget.NewLabel("")
	summary.Wrapping = fyne.TextWrapWord
	updateSummary := func() {
		tileCount, tileBytes := c.cache.DiskUsage()
		counts := c.store.Counts()
		summary.SetText(fmt.Sprintf(
			"Записано точек: %d (Разметка: %d, Скорость: %d, Пост ДПС: %d, Парковка: %d)\nТайлов в офлайн-кеше: %d (%.1f МБ)\nФайлы (в приложении «Файлы»):\n• %s  • %s  • %s",
			counts.Total,
			counts.Marking,
			counts.Speed,
			counts.DPS,
			counts.Parking,
			tileCount,
			float64(tileBytes)/(1024*1024),
			filepath.Base(jsonPath),
			filepath.Base(geoPath),
			filepath.Base(speedCamPath),
		))
	}
	updateSummary()

	var dlg dialog.Dialog
	var list *widget.List
	list = widget.NewList(
		func() int { return len(pts) },
		func() fyne.CanvasObject {
			lbl := widget.NewLabel("template")
			del := widget.NewButtonWithIcon("", theme.DeleteIcon(), nil)
			del.Importance = widget.DangerImportance
			return container.NewBorder(nil, nil, nil, del, lbl)
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			if id < 0 || id >= len(pts) {
				return
			}
			// Show newest points first.
			p := pts[len(pts)-1-id]
			ct := obj.(*fyne.Container)
			lbl := ct.Objects[0].(*widget.Label)
			del := ct.Objects[1].(*widget.Button)

			az := "—"
			if p.HeadingSource != "unavailable" {
				az = fmt.Sprintf("%.0f° %s", p.CameraAzimuthDeg, model.CardinalRU(p.CameraAzimuthDeg))
			}
			lbl.SetText(fmt.Sprintf("%s · %s · %s", p.Type.ShortLabelRU(), az, p.CreatedAt.Local().Format("15:04:05")))
			del.OnTapped = func() {
				if deleted, err := c.store.DeleteByID(p.ID); err == nil && deleted {
					pts = c.store.All()
					c.mapV.SetPoints(pts)
					c.refreshCounts()
					updateSummary()
					c.statusLabel.SetText(fmt.Sprintf("Удалена точка: %s", p.Type.ShortLabelRU()))
					list.Refresh()
				}
			}
		},
	)
	list.OnSelected = func(id widget.ListItemID) {
		if id < 0 || id >= len(pts) {
			return
		}
		p := pts[len(pts)-1-id]
		c.mapV.PanTo(p.Latitude, p.Longitude)
		c.mapV.SetSelectedID(p.ID)
		list.UnselectAll()
		if dlg != nil {
			dlg.Hide()
		}
	}

	copyGeoBtn := widget.NewButtonWithIcon("GeoJSON", theme.ContentCopyIcon(), func() {
		raw, err := c.store.GeoJSONBytes()
		if err != nil {
			c.statusLabel.SetText(fmt.Sprintf("Ошибка экспорта: %v", err))
			return
		}
		c.app.Clipboard().SetContent(string(raw))
		c.statusLabel.SetText("GeoJSON скопирован в буфер обмена.")
	})
	copySpeedCamBtn := widget.NewButtonWithIcon("SpeedCam TXT", theme.ContentCopyIcon(), func() {
		raw := c.store.SpeedCamBytes()
		c.app.Clipboard().SetContent(string(raw))
		c.statusLabel.SetText("SpeedCam TXT (iGO/Navitel) скопирован в буфер обмена.")
	})
	testVoiceBtn := widget.NewButtonWithIcon("Тест голоса", theme.VolumeUpIcon(), func() {
		c.sensor.SpeakAlert("Внимание, впереди камера на скорость, 300 метров")
		c.statusLabel.SetText("Проверка голосового оповещения...")
	})
	rearCheck := widget.NewCheck("Учитывать камеры «в спину» в режиме Водитель", func(checked bool) {
		c.detector.SetAllowRearFacing(checked)
	})
	rearCheck.Checked = c.detector.AllowRearFacing()

	listBox := container.NewStack(
		func() fyne.CanvasObject {
			r := canvas.NewRectangle(color.Transparent)
			r.SetMinSize(fyne.NewSize(300, 200))
			return r
		}(),
		list,
	)

	content := container.NewVBox(
		summary,
		container.NewGridWithColumns(2, copyGeoBtn, copySpeedCamBtn),
		testVoiceBtn,
		rearCheck,
		widget.NewSeparator(),
		listBox,
	)
	dlg = dialog.NewCustom("Точки, экспорт и водитель", "Закрыть", content, c.window)
	dlg.Resize(fyne.NewSize(360, 560))
	dlg.Show()
}
