# syntax=docker/dockerfile:1
# make image REGISTRY=registry.example.lan
#   docker run --rm -i mcp-berlin-events                     # stdio
#   docker run --rm -p 8090:8090 mcp-berlin-events -http :8090
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /mcp-berlin-events .

# distroless/static: CA roots for the upstream APIs; time zones are built into the binary.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /mcp-berlin-events /mcp-berlin-events
EXPOSE 8090
ENTRYPOINT ["/mcp-berlin-events"]
