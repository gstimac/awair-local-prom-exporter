// Command awair-local-prom-exporter exports readings from the local API of Awair
// air quality sensors as Prometheus metrics.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.uber.org/zap"
)

type App struct {
	ListenAddress     string
	ListenPort        uint64
	AwairAddresses    []string
	TimeBetweenChecks time.Duration
	TempGauge         *prometheus.GaugeVec
	HumidityGauge     *prometheus.GaugeVec
	Co2Gauge          *prometheus.GaugeVec
	VOCGauge          *prometheus.GaugeVec
	PM25Gauge         *prometheus.GaugeVec
	ScoreGauge        *prometheus.GaugeVec
	UpGauge           *prometheus.GaugeVec
	Client            *http.Client
	Logger            *zap.SugaredLogger
}

// requestTimeout bounds each request so that a hung device is reported as down.
const requestTimeout = 10 * time.Second

type AwairStats struct {
	Timestamp      time.Time `json:"timestamp"`
	Score          int       `json:"score"`
	DewPoint       float64   `json:"dew_point"`
	Temp           float64   `json:"temp"`
	Humid          float64   `json:"humid"`
	AbsHumid       float64   `json:"abs_humid"`
	Co2            int       `json:"co2"`
	Co2Est         int       `json:"co2_est"`
	Co2EstBaseline int       `json:"co2_est_baseline"`
	Voc            int       `json:"voc"`
	VocBaseline    int       `json:"voc_baseline"`
	VocH2Raw       int       `json:"voc_h2_raw"`
	VocEthanolRaw  int       `json:"voc_ethanol_raw"`
	Pm25           int       `json:"pm25"`
	Pm10Est        int       `json:"pm10_est"`
}

func main() {

	rawLogger, err := zap.NewProduction()
	if err != nil {
		panic(fmt.Sprintf("Failed to start logger: %+v", err))
	}

	sugaredLogger := rawLogger.Sugar()

	app := App{
		Client: &http.Client{Timeout: requestTimeout},
		Logger: sugaredLogger,
	}

	// Initialize Flags for configuration
	listenAddress := flag.String("listen", "0.0.0.0", "Listen address")
	listenPort := flag.Uint64("port", 2112, "Listen port number")
	awairAddresses := flag.String("awair_addresses", "http://localhost/air-data/latest", "Comma-separated list of Awair air-data URLs")
	pollFrequency := flag.String("poll_frequency", "30s", "Time to wait between polling a device, as a duration with a unit (e.g. 30s, 1m)")

	flag.Parse()

	app.ListenAddress = *listenAddress
	app.ListenPort = *listenPort
	app.AwairAddresses = parseAddresses(*awairAddresses)

	// Parse time duration from poll frequency flag
	app.TimeBetweenChecks, err = time.ParseDuration(*pollFrequency)
	if err != nil {
		app.Logger.Fatalf("Couldn't parse duration from poll_frequency (%+v): %+v", *pollFrequency, err)
	}

	// Initialize the Prometheus Gauges
	app.initializeGauges(prometheus.DefaultRegisterer)

	// Start the metrics recording goroutine
	app.recordMetrics()

	// Register the metrics handler
	http.Handle("/metrics", promhttp.Handler())

	listenString := fmt.Sprintf("%s:%d", app.ListenAddress, app.ListenPort)

	app.Logger.Infof("Awair Poller started on (%+v) polling Awair Devices at (%+v) every (%+v)", listenString, app.AwairAddresses, app.TimeBetweenChecks)

	server := &http.Server{Addr: listenString, ReadHeaderTimeout: requestTimeout}
	err = server.ListenAndServe()
	if err != nil {
		app.Logger.Fatalf("Failed to start server: %+v", err)
	}
}

// parseAddresses splits a comma-separated list, ignoring whitespace and empty entries.
func parseAddresses(list string) []string {
	var addresses []string
	for _, address := range strings.Split(list, ",") {
		if address = strings.TrimSpace(address); address != "" {
			addresses = append(addresses, address)
		}
	}
	return addresses
}

func (app *App) initializeGauges(registerer prometheus.Registerer) {
	factory := promauto.With(registerer)

	tempGauge := factory.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "awair",
		Subsystem: "climate",
		Name:      "temp_c",
		Help:      "The current temperature in C",
	}, []string{"device_address"})

	humidityGauge := factory.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "awair",
		Subsystem: "climate",
		Name:      "relative_humidity",
		Help:      "The current % relative humidity",
	}, []string{"device_address"})

	co2Gauge := factory.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "awair",
		Subsystem: "climate",
		Name:      "co2_ppm",
		Help:      "The current CO2 PPM",
	}, []string{"device_address"})

	vocGauge := factory.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "awair",
		Subsystem: "climate",
		Name:      "voc_ppb",
		Help:      "The current Volatile Organic Compound reading in parts per billion",
	}, []string{"device_address"})

	pm25Gauge := factory.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "awair",
		Subsystem: "climate",
		Name:      "pm25_ug_m3",
		Help:      "The current concentration of 2.5 micron particles in micrograms per meter cubed",
	}, []string{"device_address"})

	scoreGauge := factory.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "awair",
		Subsystem: "climate",
		Name:      "score",
		Help:      "The current Awair Score",
	}, []string{"device_address"})

	upGauge := factory.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "awair",
		Subsystem: "climate",
		Name:      "up",
		Help:      "Whether the last poll of the device succeeded (1) or failed (0)",
	}, []string{"device_address"})

	app.TempGauge = tempGauge
	app.HumidityGauge = humidityGauge
	app.Co2Gauge = co2Gauge
	app.VOCGauge = vocGauge
	app.PM25Gauge = pm25Gauge
	app.ScoreGauge = scoreGauge
	app.UpGauge = upGauge
}

// recordMetrics polls each device in its own goroutine, so that a slow device
// does not delay the others.
func (app *App) recordMetrics() {
	for _, awairAddress := range app.AwairAddresses {
		go func(address string) {
			for {
				app.pollDevice(address)
				time.Sleep(app.TimeBetweenChecks)
			}
		}(awairAddress)
	}
}

// pollDevice updates the metrics for one device. When the poll fails, the
// device's readings are removed rather than left at their last values.
func (app *App) pollDevice(awairAddress string) {
	awairStats, err := app.getAwairData(awairAddress)
	if err != nil {
		app.Logger.Errorf("Failed to poll Awair Address (%+v): %+v", awairAddress, err)
		app.UpGauge.WithLabelValues(awairAddress).Set(0)
		for _, gauge := range []*prometheus.GaugeVec{
			app.TempGauge,
			app.HumidityGauge,
			app.Co2Gauge,
			app.VOCGauge,
			app.PM25Gauge,
			app.ScoreGauge,
		} {
			gauge.DeleteLabelValues(awairAddress)
		}
		return
	}

	app.TempGauge.WithLabelValues(awairAddress).Set(awairStats.Temp)
	app.HumidityGauge.WithLabelValues(awairAddress).Set(awairStats.Humid)
	app.Co2Gauge.WithLabelValues(awairAddress).Set(float64(awairStats.Co2))
	app.VOCGauge.WithLabelValues(awairAddress).Set(float64(awairStats.Voc))
	app.PM25Gauge.WithLabelValues(awairAddress).Set(float64(awairStats.Pm25))
	app.ScoreGauge.WithLabelValues(awairAddress).Set(float64(awairStats.Score))
	app.UpGauge.WithLabelValues(awairAddress).Set(1)
}

func (app *App) getAwairData(awairAddress string) (AwairStats, error) {
	awairStats := AwairStats{}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, awairAddress, nil)
	if err != nil {
		return awairStats, fmt.Errorf("invalid address: %w", err)
	}

	resp, err := app.Client.Do(req)
	if err != nil {
		return awairStats, fmt.Errorf("GET failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return awairStats, fmt.Errorf("unexpected response status: %s", resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return awairStats, fmt.Errorf("reading response body: %w", err)
	}

	if err := json.Unmarshal(body, &awairStats); err != nil {
		return awairStats, fmt.Errorf("unmarshaling response JSON: %w", err)
	}

	return awairStats, nil
}
