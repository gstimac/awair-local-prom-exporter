package main

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// FuzzPollDevice feeds arbitrary device responses to the exporter. Whatever a
// device sends, the poll must not panic and must leave either a full set of
// readings with up=1 or no readings with up=0.
func FuzzPollDevice(f *testing.F) {
	f.Add(http.StatusOK, devicePayload)
	f.Add(http.StatusOK, `{}`)
	f.Add(http.StatusOK, `null`)
	f.Add(http.StatusOK, `{"score":1e400}`)
	f.Add(http.StatusOK, `{"timestamp":"yesterday"}`)
	f.Add(http.StatusInternalServerError, `{"error":"busy"}`)

	f.Fuzz(func(t *testing.T, status int, body string) {
		const address = "http://device.invalid/air-data/latest"

		app := newTestApp()
		app.Client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		app.pollDevice(address)

		up := testutil.ToFloat64(app.UpGauge.WithLabelValues(address))
		readings := testutil.CollectAndCount(app.ScoreGauge)
		if (up != 0 || readings != 0) && (up != 1 || readings != 1) {
			t.Errorf("up = %v with %d score series for status %d, body %q", up, readings, status, body)
		}
	})
}
