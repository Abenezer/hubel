# Build stage
FROM golang:1.25-alpine AS builder

WORKDIR /build

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the binaries
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o crawler ./cmd/crawler

# Runtime stage
FROM gcr.io/distroless/static:nonroot

# Copy the binaries from builder stage
COPY --from=builder /build/api /api
COPY --from=builder /build/crawler /crawler

# The etrade portal does not send its GlobalSign intermediate. The crawler
# appends this PEM to the system roots; ETRADE_CA_FILE points at /certs/....
COPY --from=builder /build/deploy/certs/gsgccr3evtlsca2025.crt /certs/gsgccr3evtlsca2025.crt

# Expose port
EXPOSE 3000

# Run the binary
ENTRYPOINT ["/api"]