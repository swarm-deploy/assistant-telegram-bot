FROM golang:1.27.4-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
    -o /out/assistant-telegram-bot ./cmd/assistant-telegram-bot
RUN mkdir -p /out/data && touch /out/data/.keep

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/assistant-telegram-bot /assistant-telegram-bot
COPY --from=builder --chown=65532:65532 /out/data /var/lib/assistant-telegram-bot
ENTRYPOINT ["/assistant-telegram-bot"]
CMD ["-config", "/etc/assistant-telegram-bot/config.yaml"]
