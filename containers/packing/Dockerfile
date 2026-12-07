# syntax=docker/dockerfile:1

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
# modernc.org/sqlite is pure Go and templates/assets are embedded, so a static
# binary on distroless is all the image needs.
COPY . .
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" -o /out/packing ./cmd/packing && \
    go build -trimpath -ldflags="-s -w" -o /out/backup  ./cmd/backup

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/packing /usr/local/bin/packing
COPY --from=build /out/backup  /usr/local/bin/backup
# SQLite db lives here; mounted from ./containers/packing/data.
VOLUME ["/data"]
EXPOSE 8080
CMD ["/usr/local/bin/packing"]
