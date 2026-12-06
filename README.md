# eegfaktura-belege

Zeigt Rechnungen und Gutschriften aus **EEGFaktura** im Mitgliederportal von
**eegabrechnung** an, als **Portal-Erweiterung** (eigener Tab, eingebettet als iframe).
eegabrechnung selbst wird dafür nicht verändert.

- Eigener Container, Go ohne Fremdbibliotheken, `pdftotext` (poppler) zum Auslesen
- PDFs werden **im Tab angezeigt** (pdf.js, im Image enthalten, kein CDN)
- Jedes Mitglied sieht nur seine eigenen Belege (Zuordnung über die Mitgliedsnummer)
- Erreichbar unter `https://faktura.eeg-wienergy.at`

## Ablauf

1. In EEGFaktura die Abrechnung exportieren (ZIP mit `…_Rechnung_….pdf` / `…_Gutschrift_….pdf`).
2. ZIP (oder einzelne PDFs) nach `data/eingang/<key>/` legen, z. B. `data/eingang/fichtengasse/`.
3. Der Dienst prüft den Eingang regelmäßig (Standard: jede Minute). Eine Datei wird erst
   verarbeitet, wenn sie 10 Sekunden lang unverändert ist (Upload fertig).
   - Verarbeitete Dateien landen in `data/eingang/<key>/verarbeitet/`.
   - Nicht lesbare PDFs landen in `data/fehler/<key>/`, zusammen mit einer `.txt` mit dem Grund.
   - Gleiche Belegnummer und gleicher Inhalt: wird übersprungen. Denselben Export noch einmal
     abzulegen schadet also nicht. Gleiche Nummer mit anderem Inhalt: Der Beleg wird ersetzt,
     im Log steht eine Warnung.
4. Die Belege liegen danach unter `data/belege/<key>/` (`<Belegnummer>.pdf` + `index.json`).

Aus jedem PDF wird gelesen: Art, Belegnummer, Datum, Abrechnungszeitraum, Mitgliedsnummer,
Gesamtbetrag, Zählpunkte.

## Einrichtung

### 1. Portal-Erweiterung in eegabrechnung anlegen

EEG → Einstellungen → Portal-Erweiterungen → neu:
- Titel: z. B. `Rechnungen (EEGFaktura)`
- URL: `https://faktura.eeg-wienergy.at/`
- Freigabe: alle Mitglieder oder nur die Mitgliedsnummern mit Alt-Belegen

Beim Speichern zeigt eegabrechnung den **Schlüssel** einmalig an. Notiere außerdem die
**ID der Erweiterung** und die **ID der EEG**.

### 2. Konfiguration

```bash
cp config.example.json config.json
cp .env.example .env
mkdir -p data && sudo chown 10001 data     # Container läuft als UID 10001
```

`config.json`:
- `portal_origins`: Adresse(n) des Mitgliederportals, z. B. `https://portal.eeg-wienergy.at`.
  Nur von dort darf die Seite eingebettet werden, nur von dort werden Tokens angenommen.
- `eegs[]`: ein Eintrag pro Gemeinschaft bzw. Erweiterung
  - `key`: Verzeichnisname (`a-z`, `0-9`, `-`, `_`)
  - `eeg_id`, `extension_id`: IDs aus eegabrechnung
  - `secret_env`: Name der Variable in `.env` mit dem Schlüssel (alternativ `secret` direkt)
  - `issuer` (optional): Host des Portals, wie ihn eegabrechnung als `iss` einträgt

Mehrere Gemeinschaften: pro EEG eine Erweiterung in eegabrechnung, einen Eintrag in `eegs`
und ein eigenes Eingangsverzeichnis.

### 3. Starten

```bash
docker compose up -d --build
docker compose logs -f
```

### 4. DNS und Reverse-Proxy

Der Container spricht nur HTTP und lauscht nur auf `127.0.0.1:8095`. HTTPS übernimmt der
Reverse-Proxy, der auf dem Server ohnehin vor eegabrechnung läuft. HTTPS ist Pflicht:
eegabrechnung akzeptiert für Erweiterungen nur `https://`-Adressen.

**a) DNS:** beim Domain-Anbieter einen Eintrag für `faktura.eeg-wienergy.at` anlegen, der auf
den Server zeigt. Entweder als `A`/`AAAA` mit der IP des Servers oder als `CNAME` auf den Namen,
unter dem eegabrechnung schon läuft. Prüfen mit `nslookup faktura.eeg-wienergy.at`.

**b) Proxy-Eintrag:** je nachdem, was auf dem Server läuft:

*Caddy direkt auf dem Server* (holt das Zertifikat automatisch), in `/etc/caddy/Caddyfile`:

```
faktura.eeg-wienergy.at {
    reverse_proxy 127.0.0.1:8095
}
```

danach `sudo systemctl reload caddy`.

*Caddy als Container* (z. B. `eegabrechnung-caddy` aus dem eegabrechnung-Compose):
`127.0.0.1` zeigt dort auf den Caddy-Container selbst. Daher den Belege-Container ins Netz
von Caddy hängen und über den Containernamen ansprechen:

```
faktura.eeg-wienergy.at {
    reverse_proxy eegfaktura-belege:8080
}
```

In `docker-compose.yaml` dieses Repos dazu ergänzen (Netzname mit `docker network ls` prüfen):

```yaml
services:
  eegfaktura-belege:
    networks: [proxy]
networks:
  proxy:
    external: true
    name: eegabrechnung_default
```

danach `docker compose up -d` hier und im Caddy-Verzeichnis
`docker compose exec eegabrechnung-caddy caddy reload --config /etc/caddy/Caddyfile`.

*nginx:*

```
server {
    listen 443 ssl http2;
    server_name faktura.eeg-wienergy.at;
    # ssl_certificate … (z. B. per certbot --nginx -d faktura.eeg-wienergy.at)
    location / {
        proxy_pass http://127.0.0.1:8095;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto https;
    }
}
```

Wichtig: Der Proxy darf keine eigenen `X-Frame-Options`- oder `Content-Security-Policy`-Header
setzen. Sonst blockiert der Browser die Einbettung ins Portal. Die passenden Header setzt
der Dienst selbst.

**c) Test:**
- `curl https://faktura.eeg-wienergy.at/healthz` liefert `ok`.
- Direkt im Browser aufgerufen zeigt die Seite „Diese Seite ist nur im Mitgliederportal
  verfügbar.“ So soll es sein.
- Im Mitgliederportal erscheint der Tab der Erweiterung mit den Belegen des Mitglieds.

Die Subdomain muss sich vom Portal unterscheiden. Das verlangt eegabrechnung für
Erweiterungen, und `faktura.eeg-wienergy.at` erfüllt das. In `portal_origins` gehört die
Adresse, unter der Mitglieder das Portal öffnen (ohne Pfad, z. B. `https://portal.eeg-wienergy.at`).

## Sicherheit

- Anmeldung nur über das kurzlebige Mitglieds-Token von eegabrechnung (HS256, 5 Minuten).
  Geprüft werden Signatur, `aud` (Erweiterungs-ID), `eeg_id`, Ablauf und optional `iss`.
  `alg` muss HS256 sein.
- Das Token wird nur im `Authorization`-Header geschickt, nie in einer URL.
- `Content-Security-Policy` mit `frame-ancestors` = Portal-Adressen, keine fremden Skripte.
- PDFs werden nur ausgeliefert, wenn Belegnummer **und** Mitgliedsnummer zum Token passen.

## Hinweise

- Die Mitgliedsnummer in eegabrechnung muss der aus EEGFaktura entsprechen (z. B. `EFI005`).
  Der EEGFaktura-Sync überträgt sie so.
- Herunterladen und Drucken sind im eingebetteten Tab nicht möglich, weil die iframe-Sandbox
  von eegabrechnung `allow-downloads` und `allow-modals` nicht setzt. Die Belege werden daher
  nur angezeigt.

## Entwicklung

```bash
go test ./...
go run . -config ./config.json     # PDFJS_DIR auf ein Verzeichnis mit pdf.min.mjs/pdf.worker.min.mjs setzen
go run . -config ./config.json -import-once
```
