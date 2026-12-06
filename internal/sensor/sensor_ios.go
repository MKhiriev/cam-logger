//go:build ios

package sensor

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework CoreLocation -framework UIKit -framework AVFoundation

#include <stdlib.h>

extern void camStartSensors(void);
extern void camStopSensors(void);
extern void camTriggerHaptic(void);
extern void camSetDriverMode(int enabled);
extern void camSpeakAlert(const char *textUtf8);
*/
import "C"

import (
	"sync"
	"unsafe"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/driver"
)

var (
	activeMu      sync.RWMutex
	activeManager *Manager
)

func getActiveManager() *Manager {
	activeMu.RLock()
	defer activeMu.RUnlock()
	return activeManager
}

//export goOnLocationUpdate
func goOnLocationUpdate(lat C.double, lon C.double, hAcc C.double, course C.double) {
	if m := getActiveManager(); m != nil {
		m.updateLocation(float64(lat), float64(lon), float64(hAcc), float64(course))
	}
}

//export goOnHeadingUpdate
func goOnHeadingUpdate(trueHeading C.double, magHeading C.double, headingAcc C.double, headingAvailable C.int) {
	if m := getActiveManager(); m != nil {
		m.updateHeading(float64(trueHeading), float64(magHeading), float64(headingAcc), headingAvailable != 0)
	}
}

//export goOnAuthUpdate
func goOnAuthUpdate(statusCode C.int) {
	if m := getActiveManager(); m != nil {
		m.updateAuth(authCodeToString(int(statusCode)), "")
	}
}

//export goOnLocationError
func goOnLocationError(msg *C.char) {
	if m := getActiveManager(); m != nil && msg != nil {
		m.updateAuth("", C.GoString(msg))
	}
}

func authCodeToString(code int) string {
	switch code {
	case 0:
		return "not_determined"
	case 1:
		return "restricted"
	case 2:
		return "denied"
	case 3:
		return "authorized_always"
	case 4:
		return "authorized_when_in_use"
	default:
		return "unknown"
	}
}

func startPlatform(win fyne.Window, m *Manager) {
	activeMu.Lock()
	activeManager = m
	activeMu.Unlock()

	if nativeWin, ok := win.(driver.NativeWindow); ok {
		nativeWin.RunNative(func(_ any) {
			C.camStartSensors()
		})
		return
	}
	C.camStartSensors()
}

func stopPlatform() {
	C.camStopSensors()
	activeMu.Lock()
	activeManager = nil
	activeMu.Unlock()
}

func hapticPlatform() {
	C.camTriggerHaptic()
}

func setDriverModePlatform(enabled bool) {
	if enabled {
		C.camSetDriverMode(1)
	} else {
		C.camSetDriverMode(0)
	}
}

func speakAlertPlatform(text string) {
	cStr := C.CString(text)
	defer C.free(unsafe.Pointer(cStr))
	C.camSpeakAlert(cStr)
}
