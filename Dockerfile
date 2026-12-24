FROM golang:1.27.3-alpine AS build

WORKDIR /src
COPY go.mod ./
COPY go.sum ./
COPY cmd ./cmd
COPY internal ./internal
COPY migrations ./migrations
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /chat-server ./cmd/server
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /chat-migrate ./cmd/migrate

FROM alpine:3.22

RUN adduser -D -H -u 10001 app
WORKDIR /app
COPY --from=build /chat-server /chat-server
COPY --from=build /chat-migrate /chat-migrate
COPY --from=build /src/migrations ./migrations

USER app
EXPOSE 8080 8081
ENTRYPOINT ["/chat-server"]
