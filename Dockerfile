# Образ приложения: сборка на golang:1.27.4-alpine, запуск на alpine с готовыми бинарями.
# Ядро агента приходит обычной зависимостью из go.mod, локальный путь replace в образ не попадает.
FROM golang:1.27.4-alpine AS build

WORKDIR /src

ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=local

COPY . .

RUN go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
    && go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate

FROM alpine:3.21

# ca-certificates нужны для HTTPS к провайдеру LLM, wget для healthcheck в compose
RUN apk add --no-cache ca-certificates \
    && adduser -D -u 10001 app

WORKDIR /app
COPY --from=build /out/api /out/migrate /app/

USER app
EXPOSE 8080

ENTRYPOINT ["/app/api"]
