# syntax=docker/dockerfile:1

# Build stage: compile the reconcile toolchain with Go 1.26.
FROM golang:1.26 AS builder
WORKDIR /src

# Cache module downloads (no external dependencies; still idiomatic).
COPY go.mod ./
RUN go mod download

# Bring in the source and build a static, stripped binary.
COPY . .
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/goldrecon ./cmd/reconcile

# Runtime stage: minimal, no shell, no ports, only the executable.
FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /work
COPY --from=builder /out/goldrecon /goldrecon
ENTRYPOINT ["/goldrecon"]
