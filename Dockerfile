# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
ARG TARGETOS TARGETARCH TARGETVARIANT
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w" -o /out/awair-local-prom-exporter .

FROM gcr.io/distroless/static-debian13:nonroot
LABEL org.opencontainers.image.source="https://github.com/gstimac/awair-local-prom-exporter"
LABEL org.opencontainers.image.description="Prometheus exporter for the Awair local API"
LABEL org.opencontainers.image.licenses="MIT"
COPY --from=build /out/awair-local-prom-exporter /awair-local-prom-exporter
# Numeric, so that Kubernetes can verify runAsNonRoot.
USER 65532:65532
EXPOSE 2112
ENTRYPOINT ["/awair-local-prom-exporter"]
