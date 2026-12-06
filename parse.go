package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Beleg ist ein aus einem EEGFaktura-PDF gelesener Eintrag.
type Beleg struct {
	Nummer      string   `json:"nummer"`
	Art         string   `json:"art"` // "rechnung" | "gutschrift"
	Datum       string   `json:"datum"`
	Von         string   `json:"von"`
	Bis         string   `json:"bis"`
	Mitglied    string   `json:"mitglied"`
	BetragCent  int64    `json:"betrag_cent"`
	Zaehlpunkte []string `json:"zaehlpunkte,omitempty"`
	SHA256      string   `json:"sha256"`
	Importiert  string   `json:"importiert"`
}

var (
	reArt      = regexp.MustCompile(`(?m)^\s*(RECHNUNG|GUTSCHRIFT)\b`)
	reNummer   = regexp.MustCompile(`(?m)(?:^|\s)Nummer:\s*([A-Za-z0-9][A-Za-z0-9._/-]{0,63})`)
	reDatum    = regexp.MustCompile(`(?m)(?:^|\s)Datum:\s*(\d{4}-\d{2}-\d{2})`)
	reZeitraum = regexp.MustCompile(`Abrechnungszeitraum:\s*(\d{2}\.\d{2}\.\d{4})\s*-\s*(\d{2}\.\d{2}\.\d{4})`)
	reMitglied = regexp.MustCompile(`Mitgliedsnummer:\s*(\S+)`)
	reGesamt   = regexp.MustCompile(`(?m)^\s*Gesamt:\s*(-?[\d.]+,\d{2})\s*€`)
	reZP       = regexp.MustCompile(`Zählpunkt\s+(AT[0-9A-Z]{31})`)
	reSafeNr   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// pdfText liest den Text eines PDFs mit pdftotext (poppler-utils).
func pdfText(pdf []byte) (string, error) {
	f, err := os.CreateTemp("", "beleg-*.pdf")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(pdf); err != nil {
		f.Close()
		return "", err
	}
	f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", "-l", "20", f.Name(), "-")
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("pdftotext: %v %s", err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// parseBeleg liest die Felder aus dem Text eines EEGFaktura-Belegs.
func parseBeleg(text string) (Beleg, error) {
	var b Beleg
	m := reArt.FindStringSubmatch(text)
	if m == nil {
		return b, errors.New("weder RECHNUNG noch GUTSCHRIFT gefunden")
	}
	b.Art = strings.ToLower(m[1])
	if m = reNummer.FindStringSubmatch(text); m == nil || !reSafeNr.MatchString(m[1]) {
		return b, errors.New("Belegnummer nicht gefunden")
	}
	b.Nummer = m[1]
	if m = reMitglied.FindStringSubmatch(text); m == nil {
		return b, errors.New("Mitgliedsnummer nicht gefunden")
	}
	b.Mitglied = m[1]
	if m = reDatum.FindStringSubmatch(text); m != nil {
		b.Datum = m[1]
	}
	if m = reZeitraum.FindStringSubmatch(text); m != nil {
		b.Von, b.Bis = isoDate(m[1]), isoDate(m[2])
	}
	if m = reGesamt.FindStringSubmatch(text); m == nil {
		return b, errors.New("Gesamtbetrag nicht gefunden")
	}
	cent, err := parseEuro(m[1])
	if err != nil {
		return b, err
	}
	b.BetragCent = cent
	seen := map[string]bool{}
	for _, z := range reZP.FindAllStringSubmatch(text, -1) {
		if !seen[z[1]] {
			seen[z[1]] = true
			b.Zaehlpunkte = append(b.Zaehlpunkte, z[1])
		}
	}
	return b, nil
}

func isoDate(dmy string) string {
	t, err := time.Parse("02.01.2006", dmy)
	if err != nil {
		return dmy
	}
	return t.Format("2006-01-02")
}

// parseEuro wandelt "1.234,56" in 123456 Cent.
func parseEuro(s string) (int64, error) {
	s = strings.ReplaceAll(s, ".", "")
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	parts := strings.Split(s, ",")
	if len(parts) != 2 || len(parts[1]) != 2 {
		return 0, fmt.Errorf("Betrag nicht lesbar: %q", s)
	}
	eur, err1 := strconv.ParseInt(parts[0], 10, 64)
	ct, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, fmt.Errorf("Betrag nicht lesbar: %q", s)
	}
	v := eur*100 + ct
	if neg {
		v = -v
	}
	return v, nil
}
