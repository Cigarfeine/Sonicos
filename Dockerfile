# syntax=docker/dockerfile:1

# ---- Build stage ----
FROM golang:1.26-bookworm AS build
WORKDIR /src

# CGO is required by the mattn/go-sqlite3 driver.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/sonicos ./cmd/sonicos

# ---- Runtime stage ----
FROM debian:bookworm-slim

# Runtime deps:
#  - ffmpeg/ffprobe: sticker, audio and media conversion
#  - python3 + edge-tts: !tts text-to-speech
#  - yt-dlp: !mp3/!mp4/!dl media downloads
#  - ca-certificates: outbound TLS (Supabase, WhatsApp, media sites)
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates ffmpeg python3 python3-pip \
    && rm -rf /var/lib/apt/lists/*

RUN pip3 install --no-cache-dir --break-system-packages edge-tts yt-dlp

WORKDIR /app

COPY --from=build /out/sonicos /app/sonicos
COPY cmd/static/index.html /app/cmd/static/index.html
RUN mkdir -p /app/data

ENV DATABASE_DRIVER=sqlite3
ENV DATABASE_URL=file:./data/sonicos.db?_foreign_keys=on&_journal_mode=WAL&_busy_timeout=5000
ENV BOT_PREFIX=!
ENV WORKERS=8
ENV QUEUE_SIZE=512
ENV COMMAND_TIMEOUT=60s
ENV LOG_LEVEL=info
ENV FFMPEG_PATH=ffmpeg

EXPOSE 8080

CMD ["/app/sonicos"]