# syntax=docker/dockerfile:1

# --- build stage ---
FROM golang:1.26-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /servmon ./cmd/servmon

# --- runtime stage ---
# alpine (not scratch/distroless) so /exec has a real /bin/sh available.
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata
COPY --from=build /servmon /usr/local/bin/servmon
ENTRYPOINT ["servmon"]
