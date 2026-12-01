FROM --platform=$BUILDPLATFORM golang:1.26.8-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG VERSION=0.1.0-dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-X github.com/neoscrib/eve-cli/internal/cli.Version=${VERSION}" -o /eve ./cmd/eve

FROM busybox:1.37.0-musl AS shell

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=shell /bin/ /bin/
COPY --from=build /eve /eve
ENTRYPOINT ["/eve"]
CMD ["--help"]
