package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"testing"
	"time"
)

const sampleText = `
 EEG Musterbach
      Max Muster
                                                                   Nummer: EMB-RE202600043
RECHNUNG                                                                       Datum: 2026-12-05
                                             Abrechnungszeitraum: 01.11.2026 - 30.11.2026
 Mitglied: Max Muster
 Mitgliedsnummer: EMB005
Zählpunkt AT0010000000000000001000006946165
Tarif: Bezug Privat                    13,54 kWh    12,90 ct     1,75 €
Zählpunkt AT0010000000000000001000006947113
Mitgliedsbeitrag Monatlich                          1,00 €      1,00 €
                                 Gesamt Netto:              1.203,21 €
                                 Gesamt:                    1.203,21 €
`

func TestParseBeleg(t *testing.T) {
	b, err := parseBeleg(sampleText)
	if err != nil {
		t.Fatal(err)
	}
	if b.Nummer != "EMB-RE202600043" || b.Art != "rechnung" || b.Mitglied != "EMB005" {
		t.Fatalf("Felder falsch: %+v", b)
	}
	if b.Datum != "2026-12-05" || b.Von != "2026-11-01" || b.Bis != "2026-11-30" {
		t.Fatalf("Datum falsch: %+v", b)
	}
	if b.BetragCent != 120321 {
		t.Fatalf("Betrag falsch: %d", b.BetragCent)
	}
	if len(b.Zaehlpunkte) != 2 {
		t.Fatalf("Zählpunkte: %v", b.Zaehlpunkte)
	}
}

func TestParseBelegFehlt(t *testing.T) {
	if _, err := parseBeleg("irgendein Text"); err == nil {
		t.Fatal("Fehler erwartet")
	}
}

func sign(t *testing.T, secret string, claims map[string]any) string {
	t.Helper()
	enc := base64.RawURLEncoding
	h, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	c, _ := json.Marshal(claims)
	in := enc.EncodeToString(h) + "." + enc.EncodeToString(c)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(in))
	return in + "." + enc.EncodeToString(m.Sum(nil))
}

func testCfg() *Config {
	return &Config{EEGs: []EEGConfig{{
		Key: "musterbach", ExtensionID: "11111111-1111-1111-1111-111111111111",
		EegID: "22222222-2222-2222-2222-222222222222", Secret: "geheimer-schluessel-1234", Issuer: "portal.example.at",
	}}}
}

func TestVerifyToken(t *testing.T) {
	cfg := testCfg()
	now := time.Now()
	ok := map[string]any{
		"iss": "portal.example.at", "aud": []string{"11111111-1111-1111-1111-111111111111"},
		"sub": "33333333-3333-3333-3333-333333333333", "eeg_id": "22222222-2222-2222-2222-222222222222",
		"member_no": "EMB005", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "jti": "x",
	}
	eeg, c, err := verifyToken(cfg, sign(t, "geheimer-schluessel-1234", ok), now)
	if err != nil || eeg.Key != "musterbach" || c.MemberNo != "EMB005" {
		t.Fatalf("gültiges Token abgelehnt: %v", err)
	}

	cases := map[string]func(m map[string]any) (map[string]any, string){
		"falscher Schlüssel": func(m map[string]any) (map[string]any, string) { return m, "anderer-schluessel-xyz" },
		"abgelaufen": func(m map[string]any) (map[string]any, string) {
			m["exp"] = now.Add(-5 * time.Minute).Unix()
			return m, "geheimer-schluessel-1234"
		},
		"andere EEG": func(m map[string]any) (map[string]any, string) {
			m["eeg_id"] = "44444444-4444-4444-4444-444444444444"
			return m, "geheimer-schluessel-1234"
		},
		"andere Erweiterung": func(m map[string]any) (map[string]any, string) {
			m["aud"] = "55555555-5555-5555-5555-555555555555"
			return m, "geheimer-schluessel-1234"
		},
		"falscher Aussteller": func(m map[string]any) (map[string]any, string) {
			m["iss"] = "boese.example"
			return m, "geheimer-schluessel-1234"
		},
		"ohne Mitgliedsnummer": func(m map[string]any) (map[string]any, string) {
			delete(m, "member_no")
			return m, "geheimer-schluessel-1234"
		},
	}
	for name, mod := range cases {
		m := map[string]any{}
		for k, v := range ok {
			m[k] = v
		}
		claims, secret := mod(m)
		if _, _, err := verifyToken(cfg, sign(t, secret, claims), now); err == nil {
			t.Errorf("%s: Token hätte abgelehnt werden müssen", name)
		}
	}

	// alg=none
	enc := base64.RawURLEncoding
	h, _ := json.Marshal(map[string]string{"alg": "none"})
	c2, _ := json.Marshal(ok)
	if _, _, err := verifyToken(cfg, enc.EncodeToString(h)+"."+enc.EncodeToString(c2)+".", now); err == nil {
		t.Error("alg=none akzeptiert")
	}
}
