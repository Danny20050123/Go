# Build the Go binary in a container with the Go toolchain installed.
FROM golang:1.27-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /api ./cmd/api

# Run only the compiled binary in a small image without the Go toolchain.
FROM alpine:3.22

RUN addgroup -S app && adduser -S app -G app
COPY --from=build /api /api

USER app
EXPOSE 8080

CMD ["/api"]
