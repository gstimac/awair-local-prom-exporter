# Awair Local Prometheus Exporter

It's a Prometheus Exporter that talks to a local Awair device over its local JSON API and exports its metrics.

## Installation

Install with the Go CLI or by downloading a binary from the Releases page.

```shell
$ go install github.com/gstimac/awair-local-prom-exporter@latest
```

Run the binary with default arguments or provide your own:

```shell
$ awair-local-prom-exporter --help
Usage of awair-local-prom-exporter:
  -awair_addresses string
        Comma-separated list of Awair air-data URLs (default "http://localhost/air-data/latest")
  -listen string
        Listen address (default "0.0.0.0")
  -poll_frequency string
        Time to wait between polling a device, as a duration with a unit (e.g. 30s, 1m) (default "30s")
  -port uint
        Listen port number (default 2112)
```

### Metrics

All metrics are gauges labelled with `device_address`:

- `awair_climate_up`: 1 if the last poll succeeded, 0 if it failed
- `awair_climate_score`
- `awair_climate_temp_c`
- `awair_climate_relative_humidity`
- `awair_climate_co2_ppm`
- `awair_climate_voc_ppb`
- `awair_climate_pm25_ug_m3`

Each device is polled independently with a 10 second request timeout. While a device
is failing, only `awair_climate_up` is exported for it.

### Docker

```shell
$ docker run -d -p 2112:2112 ghcr.io/gstimac/awair-local-prom-exporter:latest \
    -awair_addresses http://<local_awair_device_address>/air-data/latest
```

### Kubernetes (Helm)

```shell
$ helm install awair oci://ghcr.io/gstimac/charts/awair-local-prom-exporter \
    --set 'devices={http://<local_awair_device_address>/air-data/latest}'
```

`devices` is the only value you must set. See
[values.yaml](charts/awair-local-prom-exporter/values.yaml) for the rest, including
`serviceMonitor.enabled` for the Prometheus Operator.

The image and chart exist once the first release is published. GitHub may create the
packages as private; change their visibility in the package settings to allow
anonymous pulls.

### Integration test

`test/integration.sh` builds the image and installs the chart into a temporary cluster
with a fake device. It needs Docker, kubectl, Helm and kind or k3d.

### Releasing

Pushing a version tag runs the tests and analysis and, if they all pass, publishes a
release with binaries for Linux and macOS, a multi-architecture image and the Helm chart:

```shell
$ git tag v0.1.0
$ git push origin v0.1.0
```

### Configure Exporter with Systemd

Configure a Systemd Unit to run the exporter:

```shell
$ sudo cat << EOF > /etc/systemd/system/prometheus-awair-exporter.service
[Unit]
Description=Prometheus exporter for Awair Air Sensors
Documentation=https://github.com/gstimac/awair-local-prom-exporter

[Service]
Restart=always
User=prometheus
ExecStart=/<path_to_binary>/awair-local-prom-exporter --port 2155 --listen 0.0.0.0 --awair_addresses http://<local_awair_device_address>/air-data/latest --poll_frequency 30s

[Install]
WantedBy=multi-user.target
EOF
```

Enable the Systemd unit:

```shell
$ sudo systemctl enable prometheus-awair-exporter.service
```

### Configure Prometheus to Scrape Exporter

Assuming you're running your prometheus instance on the same host as the Systemd unit you can configure Prometheus to scrape as follows:

Open your `/etc/prometheus/prometheus.yml` config and add the following:

```yaml
scrape_configs:
    - job_name: awair
    scrape_interval: 30s
    static_configs:
    - targets:
        - 127.0.0.1:2155
```
