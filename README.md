# eegfaktura-belege

Zeigt Rechnungen und Gutschriften aus **EEGFaktura** im Mitgliederportal von
**eegabrechnung** an, als **Portal-Erweiterung** (eigener Tab, eingebettet als iframe).
eegabrechnung selbst wird dafür nicht verändert.

- Eigener Container, Go ohne Fremdbibliotheken, `pdftotext` (poppler) zum Auslesen
- PDFs werden **im Tab angezeigt** (pdf.js, im Image enthalten, kein CDN) und lassen sich herunterladen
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

### 3. Docker-Netz von eegabrechnung

Der Container hat keinen Port nach außen. Er hängt im Docker-Netz von eegabrechnung, damit
der Caddy-Container `eegabrechnung-caddy` ihn unter `eegfaktura-belege:8080` erreicht.

```bash
docker network ls | grep eegabrechnung
```

Heißt das Netz nicht `eegabrechnung_default` (der Name hängt vom Verzeichnis ab, in dem
eegabrechnung liegt), trage den richtigen Namen in `.env` ein:

```
EEGABRECHNUNG_NETWORK=meinverzeichnis_default
```

### 4. Starten

eegabrechnung muss laufen, damit das Netz existiert.

```bash
docker compose up -d --build
docker compose logs -f
```

### 5. DNS und Caddy (Container von eegabrechnung)

HTTPS und Zertifikat übernimmt der Caddy-Container von eegabrechnung. HTTPS ist Pflicht:
eegabrechnung akzeptiert für Erweiterungen nur `https://`-Adressen.

**a) DNS:** beim Domain-Anbieter einen Eintrag für `faktura.eeg-wienergy.at` anlegen, der auf
den Server zeigt. Entweder als `A`/`AAAA` mit der IP des Servers oder als `CNAME` auf den Namen,
unter dem eegabrechnung schon läuft. Prüfen mit `nslookup faktura.eeg-wienergy.at`.
Der Eintrag muss stehen, bevor Caddy neu startet, sonst bekommt Caddy kein Zertifikat.

**b) Caddyfile ergänzen:** im eegabrechnung-Verzeichnis ans Ende von `caddy/Caddyfile`:

```
faktura.eeg-wienergy.at {
    reverse_proxy eegfaktura-belege:8080
}
```

**c) Caddy neu starten** (im eegabrechnung-Verzeichnis):

```bash
docker compose --profile caddy restart eegabrechnung-caddy
docker compose --profile caddy logs -f eegabrechnung-caddy   # Zertifikat für faktura.… sollte erscheinen
```

Ein Neustart statt `caddy reload` ist Absicht: Die Caddyfile ist als einzelne Datei
eingebunden, und nach dem Bearbeiten sieht der laufende Container sonst oft noch die alte
Fassung.

Hinweis: `caddy/Caddyfile` ist eine Datei aus dem eegabrechnung-Repo. Ändert sie sich bei einem
Update, musst du den Block beim `git pull` übernehmen.

Für den Proxy bitte keine eigenen `X-Frame-Options`- oder `Content-Security-Policy`-Header
ergänzen. Sonst blockiert der Browser die Einbettung ins Portal. Die passenden Header setzt
der Dienst selbst.

**d) Test:**
- `curl https://faktura.eeg-wienergy.at/healthz` liefert `ok`.
- Im eegabrechnung-Verzeichnis prüft
  `docker compose --profile caddy exec eegabrechnung-caddy wget -qO- http://eegfaktura-belege:8080/healthz`,
  ob Caddy den Container im Netz erreicht (Antwort `ok`).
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
- Herunterladen funktioniert nur, wenn eegabrechnung in der iframe-Sandbox der Erweiterungen
  `allow-downloads` setzt (`web/lib/portal-extensions.ts`). Ohne das blockiert der Browser den
  Download still, die Anzeige im Tab geht trotzdem. Drucken aus dem Tab ist nicht möglich
  (dafür fehlt `allow-modals`); das heruntergeladene PDF lässt sich normal drucken.

## Entwicklung

```bash
go test ./...
go run . -config ./config.json     # PDFJS_DIR auf ein Verzeichnis mit pdf.min.mjs/pdf.worker.min.mjs setzen
go run . -config ./config.json -import-once
```
