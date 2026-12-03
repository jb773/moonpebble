# Builds both the Home Assistant add-on and the standalone image.
# Result: one static binary on an empty base image (~15 MB).
FROM golang:1.27-alpine AS build
WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /moonpebble .

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /moonpebble /moonpebble
ENV DATA_DIR=/data LISTEN=:3581
EXPOSE 3581
VOLUME /data
ENTRYPOINT ["/moonpebble"]

LABEL io.hass.type="addon" io.hass.version="0.4.1" \
      org.opencontainers.image.title="Moonpebble" \
      org.opencontainers.image.licenses="AGPL-3.0"
