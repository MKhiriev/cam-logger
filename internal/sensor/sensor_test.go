package sensor

import (
	"sync/atomic"
	"testing"

	"github.com/rasul/cam-logger/internal/model"
)

func TestManagerUpdatesAndSubscription(t *testing.T) {
	m := NewManager()

	var calls atomic.Int32
	var lastSnap model.SensorSnapshot
	m.Subscribe(func(snap model.SensorSnapshot) {
		calls.Add(1)
		lastSnap = snap
	})

	if calls.Load() != 1 {
		t.Fatalf("expected immediate initial callback, got %d", calls.Load())
	}

	m.updateAuth("authorized_when_in_use", "")
	m.updateLocation(55.751, 37.618, 4.2, 120.0)
	m.updateHeading(145.5, 136.0, 5.0, true)

	got := m.Latest()
	if !got.HasLocation || !got.HasHeading {
		t.Fatalf("expected location and heading flags true, got %+v", got)
	}
	if got.Latitude != 55.751 || got.Longitude != 37.618 {
		t.Fatalf("unexpected coordinates: %+v", got)
	}
	deg, src := got.EffectiveHeading()
	if src != "true" || deg != 145.5 {
		t.Fatalf("unexpected effective heading: (%v, %q)", deg, src)
	}
	if lastSnap.AuthStatus != "authorized_when_in_use" {
		t.Fatalf("unexpected auth status: %q", lastSnap.AuthStatus)
	}

	// Uncalibrated sample should not erase availability or crash.
	m.updateHeading(-1, 130, -1, true)
	got = m.Latest()
	if got.HeadingAccuracy >= 0 {
		t.Fatalf("expected negative accuracy preserved for UI warning, got %v", got.HeadingAccuracy)
	}
	if _, src := got.EffectiveHeading(); src != "unavailable" {
		t.Fatalf("expected unavailable heading when HeadingAccuracy < 0, got %q", src)
	}
}
