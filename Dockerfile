FROM golang:1.24-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -o /out/api ./cmd/api \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -o /out/bot ./cmd/bot \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -o /out/worker ./cmd/worker

FROM alpine:3.21

RUN addgroup -S gamarjoba && adduser -S -G gamarjoba gamarjoba
WORKDIR /app
COPY --from=build /out/ ./
USER gamarjoba

EXPOSE 8080
ENTRYPOINT ["/app/api"]
