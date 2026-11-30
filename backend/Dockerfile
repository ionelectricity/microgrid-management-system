# syntax=docker/dockerfile:1
#
# Multi-architecture image of dc-ems:
#
#   docker buildx build --platform linux/arm64,linux/amd64,linux/arm/v7 \
#     --build-arg VERSION=$(git describe --tags --always) -t dc-ems backend
#
#   docker run -d --name dc-ems --network host \
#     -v /etc/dc-ems:/etc/dc-ems:ro -v dc-ems-data:/var/lib/dc-ems \
#     --device /dev/ttyUSB0 dc-ems
#
# Host networking lets the service bind the plant LAN address given in
# config.yaml. The database must live in /var/lib/dc-ems (storage.path).

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/dc-ems ./cmd/dc-ems

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/dc-ems /usr/local/bin/dc-ems
VOLUME ["/var/lib/dc-ems"]
EXPOSE 8443
ENV GOMEMLIMIT=200MiB
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/dc-ems"]
CMD ["run", "--config", "/etc/dc-ems/config.yaml"]
