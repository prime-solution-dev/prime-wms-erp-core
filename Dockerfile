# syntax=docker/dockerfile:1
FROM golang:1.25 AS builder

WORKDIR /app

ENV GOPRIVATE=github.com/prime-solution-dev/*

COPY go.mod go.sum ./
RUN --mount=type=secret,id=github_token,required=true \
    --mount=type=tmpfs,target=/root \
    set -eu; \
    test -s /run/secrets/github_token; \
    umask 077; \
    printf 'machine github.com\nlogin x-access-token\npassword %s\n' \
        "$(cat /run/secrets/github_token)" > /root/.netrc; \
    go mod download

COPY . .
COPY ./cmd/.env .env

ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOARCH=amd64

RUN go build -o wms-erp-core ./cmd

FROM alpine:3.20

WORKDIR /app

RUN apk add --no-cache ca-certificates nano

COPY --from=builder /app/wms-erp-core .
COPY --from=builder /app/.env .

EXPOSE 9115

CMD ["./wms-erp-core"]
