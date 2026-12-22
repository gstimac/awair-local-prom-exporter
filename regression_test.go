package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
)

// devicePayload has every field of an Awair Element local API response.
const devicePayload = `{"timestamp":"2026-01-01T12:34:56.789Z","score":87,"dew_point":7.6,"temp":21.5,
"humid":40.5,"abs_humid":7.7,"co2":600,"co2_est":610,"co2_est_baseline":35000,"voc":120,
"voc_baseline":37000,"voc_h2_raw":25,"voc_ethanol_raw":36,"pm25":3,"pm10_est":4}`

// Dashboards and alerts depend on the metric names, help texts, types and labels.
func TestExportedMetricsAreUnchanged(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(devicePayload))
	}))
	defer server.Close()

	registry := prometheus.NewRegistry()
	app := &App{Client: server.Client(), Logger: zap.NewNop().Sugar()}
	app.initializeGauges(registry)
	app.pollDevice(server.URL)

	expected := strings.ReplaceAll(`
# HELP awair_climate_co2_ppm The current CO2 PPM
# TYPE awair_climate_co2_ppm gauge
awair_climate_co2_ppm{device_address="URL"} 600
# HELP awair_climate_pm25_ug_m3 The current concentration of 2.5 micron particles in micrograms per meter cubed
# TYPE awair_climate_pm25_ug_m3 gauge
awair_climate_pm25_ug_m3{device_address="URL"} 3
# HELP awair_climate_relative_humidity The current % relative humidity
# TYPE awair_climate_relative_humidity gauge
awair_climate_relative_humidity{device_address="URL"} 40.5
# HELP awair_climate_score The current Awair Score
# TYPE awair_climate_score gauge
awair_climate_score{device_address="URL"} 87
# HELP awair_climate_temp_c The current temperature in C
# TYPE awair_climate_temp_c gauge
awair_climate_temp_c{device_address="URL"} 21.5
# HELP awair_climate_up Whether the last poll of the device succeeded (1) or failed (0)
# TYPE awair_climate_up gauge
awair_climate_up{device_address="URL"} 1
# HELP awair_climate_voc_ppb The current Volatile Organic Compound reading in parts per billion
# TYPE awair_climate_voc_ppb gauge
awair_climate_voc_ppb{device_address="URL"} 120
`, "URL", server.URL)

	if err := testutil.GatherAndCompare(registry, strings.NewReader(expected)); err != nil {
		t.Error(err)
	}
}

func TestHungDeviceDoesNotDelayOthers(t *testing.T) {
	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release
	}))
	defer hung.Close()
	defer close(release)

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(devicePayload))
	}))
	defer healthy.Close()

	app := newTestApp()
	app.Client = &http.Client{Timeout: time.Minute}
	app.AwairAddresses = []string{hung.URL, healthy.URL}
	// Long enough that each device is polled only once during the test.
	app.TimeBetweenChecks = time.Hour
	app.recordMetrics()

	deadline := time.Now().Add(5 * time.Second)
	for testutil.ToFloat64(app.UpGauge.WithLabelValues(healthy.URL)) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("healthy device was not polled while another device was hung")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
