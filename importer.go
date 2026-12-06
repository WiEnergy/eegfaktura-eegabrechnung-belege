package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Importer verarbeitet ZIPs und PDFs aus data/eingang/<key>/.
//   - erfolgreich verarbeitete Dateien wandern nach eingang/<key>/verarbeitet/
//   - nicht lesbare Belege landen in fehler/<key>/ mit einer .txt-Begründung
type Importer struct {
	cfg   *Config
	store *Store
	log   *slog.Logger
}

const (
	maxPDFBytes    = 20 << 20
	maxZipEntries  = 5000
	settleDuration = 10 * time.Second // Datei muss so lange unverändert sein (Upload fertig)
)

func (im *Importer) dirs(key string) (in, done, fail string) {
	return filepath.Join(im.cfg.DataDir, "eingang", key),
		filepath.Join(im.cfg.DataDir, "eingang", key, "verarbeitet"),
		filepath.Join(im.cfg.DataDir, "fehler", key)
}

func (im *Importer) ensureDirs() error {
	for _, e := range im.cfg.EEGs {
		in, done, fail := im.dirs(e.Key)
		for _, d := range []string{in, done, fail} {
			if err := os.MkdirAll(d, 0o750); err != nil {
				return err
			}
		}
	}
	return nil
}

func (im *Importer) Run(stop <-chan struct{}) {
	t := time.NewTicker(time.Duration(im.cfg.ScanIntervalSeconds) * time.Second)
	defer t.Stop()
	im.ScanAll()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			im.ScanAll()
		}
	}
}

func (im *Importer) ScanAll() {
	for _, e := range im.cfg.EEGs {
		im.scan(e.Key)
	}
}

func (im *Importer) scan(key string) {
	in, done, _ := im.dirs(key)
	entries, err := os.ReadDir(in)
	if err != nil {
		im.log.Error("eingang nicht lesbar", "eeg", key, "err", err)
		return
	}
	for _, de := range entries {
		if !de.Type().IsRegular() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(de.Name()))
		if ext != ".zip" && ext != ".pdf" {
			continue
		}
		info, err := de.Info()
		if err != nil || time.Since(info.ModTime()) < settleDuration {
			continue
		}
		path := filepath.Join(in, de.Name())
		var stats importStats
		if ext == ".zip" {
			err = im.importZip(key, path, &stats)
		} else {
			var data []byte
			data, err = readLimited(path, maxPDFBytes)
			if err == nil {
				im.importPDF(key, de.Name(), data, &stats)
			}
		}
		if err != nil {
			im.log.Error("import fehlgeschlagen", "eeg", key, "datei", de.Name(), "err", err)
			im.fail(key, de.Name(), nil, err.Error())
			os.Remove(path)
			continue
		}
		target := filepath.Join(done, time.Now().Format("20060102-150405")+"_"+de.Name())
		if err := os.Rename(path, target); err != nil {
			im.log.Error("verschieben fehlgeschlagen", "datei", path, "err", err)
		}
		im.log.Info("import", "eeg", key, "datei", de.Name(), "neu", stats.neu, "ersetzt", stats.ersetzt,
			"unverändert", stats.gleich, "fehler", stats.fehler, "gesamt", im.store.Count(key))
	}
}

type importStats struct{ neu, ersetzt, gleich, fehler int }

func (im *Importer) importZip(key, path string, st *importStats) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("zip: %w", err)
	}
	defer zr.Close()
	if len(zr.File) > maxZipEntries {
		return fmt.Errorf("zip enthält zu viele Dateien (%d)", len(zr.File))
	}
	for _, f := range zr.File {
		name := filepath.Base(f.Name)
		if f.FileInfo().IsDir() || !strings.EqualFold(filepath.Ext(name), ".pdf") || strings.HasPrefix(name, ".") {
			continue
		}
		if f.UncompressedSize64 > maxPDFBytes {
			st.fehler++
			im.fail(key, name, nil, "PDF zu groß")
			continue
		}
		rc, err := f.Open()
		if err != nil {
			st.fehler++
			im.fail(key, name, nil, err.Error())
			continue
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxPDFBytes+1))
		rc.Close()
		if err != nil || len(data) > maxPDFBytes {
			st.fehler++
			im.fail(key, name, nil, "PDF nicht lesbar oder zu groß")
			continue
		}
		im.importPDF(key, name, data, st)
	}
	return nil
}

func (im *Importer) importPDF(key, name string, data []byte, st *importStats) {
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		st.fehler++
		im.fail(key, name, data, "keine PDF-Datei")
		return
	}
	text, err := pdfText(data)
	if err != nil {
		st.fehler++
		im.fail(key, name, data, err.Error())
		return
	}
	b, err := parseBeleg(text)
	if err != nil {
		st.fehler++
		im.fail(key, name, data, err.Error())
		return
	}
	sum := sha256.Sum256(data)
	b.SHA256 = hex.EncodeToString(sum[:])
	b.Importiert = time.Now().UTC().Format(time.RFC3339)
	res, err := im.store.Put(key, b, data)
	if err != nil {
		st.fehler++
		im.fail(key, name, data, "speichern: "+err.Error())
		return
	}
	switch res {
	case "neu":
		st.neu++
	case "ersetzt":
		st.ersetzt++
		im.log.Warn("Beleg ersetzt (gleiche Nummer, anderer Inhalt)", "eeg", key, "nummer", b.Nummer)
	default:
		st.gleich++
	}
}

func (im *Importer) fail(key, name string, data []byte, reason string) {
	_, _, failDir := im.dirs(key)
	base := time.Now().Format("20060102-150405") + "_" + filepath.Base(name)
	if data != nil {
		_ = os.WriteFile(filepath.Join(failDir, base), data, 0o640)
	}
	_ = os.WriteFile(filepath.Join(failDir, base+".txt"), []byte(reason+"\n"), 0o640)
	im.log.Warn("Beleg abgelehnt", "eeg", key, "datei", name, "grund", reason)
}

func readLimited(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("Datei zu groß")
	}
	return data, nil
}
