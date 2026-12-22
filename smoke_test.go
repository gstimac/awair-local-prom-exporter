package main

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestBinaryUnderRaceDetector runs the real program, built with the race
// detector, against fake devices while scraping it.
func TestBinaryUnderRaceDetector(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binary")
	}

	binary := filepath.Join(t.TempDir(), "exporter")
	if output, err := exec.Command("go", "build", "-race", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, output)
	}

	healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(devicePayload))
	}))
	defer healthy.Close()

	var requests atomic.Int64
	flapping := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1)%2 == 0 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(devicePayload))
	}))
	defer flapping.Close()

	broken := httptest.NewServer(http.NotFoundHandler())
	defer broken.Close()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	listener.Close()

	var stderr bytes.Buffer
	cmd := exec.Command(binary, "-listen", "127.0.0.1", "-port", port, "-poll_frequency", "10ms",
		"-awair_addresses", strings.Join([]string{healthy.URL, flapping.URL, broken.URL}, ","))
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}
	defer stop()

	want := []string{
		`awair_climate_up{device_address="` + healthy.URL + `"} 1`,
		`awair_climate_score{device_address="` + healthy.URL + `"} 87`,
		`awair_climate_up{device_address="` + broken.URL + `"} 0`,
	}

	// Keep scraping for a while so that reads overlap with many polls.
	var metrics string
	for start := time.Now(); time.Since(start) < 2*time.Second || !containsAll(metrics, want); {
		if time.Since(start) > 10*time.Second {
			stop()
			t.Fatalf("expected metrics %q, got:\n%s\nstderr:\n%s", want, metrics, stderr.String())
		}
		if resp, err := http.Get("http://" + address + "/metrics"); err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			metrics = string(body)
		}
		time.Sleep(10 * time.Millisecond)
	}

	stop()
	if strings.Contains(stderr.String(), "DATA RACE") {
		t.Errorf("data race detected:\n%s", stderr.String())
	}
}

func containsAll(s string, substrings []string) bool {
	for _, substring := range substrings {
		if !strings.Contains(s, substring) {
			return false
		}
	}
	return true
}
