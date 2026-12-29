FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /umagpbot ./cmd/umagpbot && mkdir /empty-data

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /app
COPY --from=build /umagpbot /app/umagpbot
COPY --chown=65532:65532 --from=build /empty-data /app/data
ENV DB_PATH=/app/data/umagp.db HEALTH_ADDR=0.0.0.0:8080
EXPOSE 8080
VOLUME ["/app/data"]
ENTRYPOINT ["/app/umagpbot"]
