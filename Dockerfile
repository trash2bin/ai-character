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

# GOGC держит компилятор в памяти небольшой VM: сборка тяжёлых пакетов иначе упирается в лимит демона
ENV CGO_ENABLED=0 \
    GOTOOLCHAIN=local \
    GOGC=20

COPY . .
COPY --from=client /web/dist /src/web/dist

# сборки идут отдельными шагами: одна команда на четыре бинаря упирается в память демона
RUN go build -trimpath -ldflags="-s -w" -p 2 -o /out/api ./cmd/api
RUN go build -trimpath -ldflags="-s -w" -p 2 -o /out/migrate ./cmd/migrate
RUN go build -trimpath -ldflags="-s -w" -p 2 -o /out/seed ./cmd/seed
RUN go build -trimpath -ldflags="-s -w" -p 2 -o /out/reindex ./cmd/reindex

FROM alpine:3.21

# ca-certificates нужны для HTTPS к провайдеру LLM, wget для healthcheck в compose,
# tzdata — для таймзоны города из cities.timezone: без базы зон сид и жизнь падают
RUN apk add --no-cache ca-certificates tzdata \
    && adduser -D -u 10001 app

WORKDIR /app
COPY --from=build /out/api /out/migrate /out/seed /out/reindex /app/
COPY --from=build /src/docs/seed /app/docs/seed

USER app
EXPOSE 8080

ENTRYPOINT ["/app/api"]
