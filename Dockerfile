# pdf.js für die Anzeige im Browser (wird ins Image kopiert, kein CDN zur Laufzeit)
FROM node:22-alpine AS pdfjs
WORKDIR /p
RUN npm pack pdfjs-dist@4.10.38 --silent && tar xzf pdfjs-dist-4.10.38.tgz

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/eegfaktura-belege .

FROM alpine:3.22
RUN apk add --no-cache poppler-utils ca-certificates tzdata \
 && adduser -D -H -u 10001 belege \
 && mkdir -p /data /config && chown belege /data
COPY --from=build /out/eegfaktura-belege /app/eegfaktura-belege
COPY --from=pdfjs /p/package/build/pdf.min.mjs /p/package/build/pdf.worker.min.mjs /app/pdfjs/
ENV TZ=Europe/Vienna PDFJS_DIR=/app/pdfjs BELEGE_CONFIG=/config/config.json
USER belege
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["/app/eegfaktura-belege"]
