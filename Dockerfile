# Образ приложения: клиент собирается Node, бинари на golang:1.27.4-alpine, запуск на alpine.
# Ядро агента приходит обычной зависимостью из go.mod, локальный путь replace в образ не попадает.
FROM node:24-alpine AS client

WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.27.4-alpine AS build

WORKDIR /src

ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=local

COPY . .
COPY --from=client /web/dist /src/web/dist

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
