# syntax=docker/dockerfile:1
# Peitho review server. Build: docker build -t peitho .
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS TARGETARCH
# Cross-compile on the build machine: no emulation needed for arm64.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/peitho ./cmd/peitho \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/peitho /usr/local/bin/peitho
COPY --from=build --chown=nonroot:nonroot /out/data /data
VOLUME /data
EXPOSE 8790
ENV PEITHO_ADDR=0.0.0.0:8790 PEITHO_DATA=/data
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["/usr/local/bin/peitho", "health"]
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/peitho"]
CMD ["serve"]
