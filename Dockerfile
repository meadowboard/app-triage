# The Triage app as a container image. Build from the repository root:
#
#   docker build --build-arg VERSION=1.0.0 -t meadowboard-triage .
#
# The image runs the app as an unprivileged user on port 8080. Settings come
# from the environment (see the README); without MEADOWBOARD_CLIENT_ID it
# only serves its manifest, so it can be installed first. The event feed
# keeps its position in /var/lib/meadowboard-triage: mount a volume there to
# keep it across container restarts.

# The build stage runs on the builder's own platform and cross-compiles, so
# multi-platform images build without emulation.
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=0.1.0
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/meadowboard-triage ./cmd/meadowboard-triage
RUN mkdir -p /out/state

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/meadowboard-triage /usr/local/bin/meadowboard-triage
COPY --from=build --chown=nonroot:nonroot /out/state /var/lib/meadowboard-triage
ENV TRIAGE_STATE_DIR=/var/lib/meadowboard-triage
USER nonroot:nonroot
VOLUME /var/lib/meadowboard-triage
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/meadowboard-triage"]
