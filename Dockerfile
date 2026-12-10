FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /deploy-service ./cmd/api

FROM gcr.io/distroless/static-debian12
COPY --from=build /deploy-service /deploy-service
ENV CONFIG_PATH=/config.yaml
EXPOSE 8000
ENTRYPOINT ["/deploy-service"]
