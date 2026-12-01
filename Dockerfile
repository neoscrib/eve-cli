FROM golang:1.26.8-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ cmd/
COPY internal/ internal/
ARG VERSION=0.1.0-dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/neoscrib/eve-cli/internal/cli.Version=${VERSION}" -o /eve ./cmd/eve

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /eve /eve
ENTRYPOINT ["/eve"]
CMD ["--help"]
