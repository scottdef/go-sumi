# syntax=docker/dockerfile:1
# sumi from source: build with the one toolchain sumi accepts, ship only the
# static binary. Build from the repository root:
#   docker build -f docs/examples/Dockerfile -t sumi .
#   docker build -f docs/examples/Dockerfile --build-arg TAGS=glass -t sumi-glass .
# The build stage runs on the builder's own platform and cross-compiles, so a
# multi-platform build (docker buildx --platform linux/amd64,linux/arm64)
# needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.24.13 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TAGS=
ARG TARGETOS TARGETARCH
# GOEXPERIMENT=synctest is what makes `sumi sim` and the Network pane work.
RUN CGO_ENABLED=0 GOTOOLCHAIN=local GOEXPERIMENT=synctest GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -buildvcs=false -tags "$TAGS" \
      -ldflags "-s -w -buildid= -X main.version=$VERSION" \
      -o /out/sumi ./cmd/sumi \
 && mkdir -p /out/fs/tmp /out/fs/work && chmod 1777 /out/fs/tmp && chown 65534:65534 /out/fs/work

FROM scratch
COPY --from=build /out/sumi /sumi
# scratch has no /tmp and no home. Copying the folders' parent keeps their
# modes: /tmp is sticky and world-writable, so any --user works, and sumi ctl
# makes its own 0700 folder inside it.
COPY --from=build /out/fs/ /
ENV HOME=/tmp XDG_RUNTIME_DIR=/tmp
USER 65534:65534
WORKDIR /work
EXPOSE 8080
ENTRYPOINT ["/sumi"]
CMD ["serve", "-addr", "0.0.0.0:8080", "/work"]
