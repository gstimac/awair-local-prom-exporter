package main

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
)

const reading = `{"timestamp":"2026-01-01T00:00:00.000Z","score":87,"temp":21.5,"humid":40.5,"co2":600,"voc":120,"pm25":3}`

func newTestApp() *App {
	app := &App{
		Client: &http.Client{Timeout: 100 * time.Millisecond},
		Logger: zap.NewNop().Sugar(),
	}
	app.initializeGauges(prometheus.NewRegistry())
	return app
}

func TestPollDeviceSetsReadings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(reading))
	}))
	defer server.Close()

	app := newTestApp()
	app.pollDevice(server.URL)

	for name, tc := range map[string]struct {
		gauge *prometheus.GaugeVec
		want  float64
	}{
		"up":       {app.UpGauge, 1},
		"score":    {app.ScoreGauge, 87},
		"temp":     {app.TempGauge, 21.5},
		"humidity": {app.HumidityGauge, 40.5},
		"co2":      {app.Co2Gauge, 600},
		"voc":      {app.VOCGauge, 120},
		"pm25":     {app.PM25Gauge, 3},
	} {
		if got := testutil.ToFloat64(tc.gauge.WithLabelValues(server.URL)); got != tc.want {
			t.Errorf("%s = %v, want %v", name, got, tc.want)
		}
	}
}

func TestPollDeviceFailureRemovesReadings(t *testing.T) {
	for name, failure := range map[string]http.HandlerFunc{
		"error status with JSON body": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte(`{"error":"busy"}`))
		},
		"invalid JSON": func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("not json"))
		},
		"timeout": func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			failing := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if failing {
					failure(w, r)
					return
				}
				w.Write([]byte(reading))
			}))
			defer server.Close()

			app := newTestApp()
			app.pollDevice(server.URL)
			failing = true
			app.pollDevice(server.URL)

			if got := testutil.ToFloat64(app.UpGauge.WithLabelValues(server.URL)); got != 0 {
				t.Errorf("up = %v, want 0", got)
			}
			for _, gauge := range []*prometheus.GaugeVec{
				app.TempGauge, app.HumidityGauge, app.Co2Gauge,
				app.VOCGauge, app.PM25Gauge, app.ScoreGauge,
			} {
				if got := testutil.CollectAndCount(gauge); got != 0 {
					t.Errorf("series left after failure = %d, want 0", got)
				}
			}
		})
	}
}

func TestParseAddresses(t *testing.T) {
	got := parseAddresses(" http://a/air-data/latest, http://b/air-data/latest ,")
	want := []string{"http://a/air-data/latest", "http://b/air-data/latest"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseAddresses = %q, want %q", got, want)
	}
}
