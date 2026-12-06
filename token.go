package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Prüfung des Mitglieds-Tokens, das eegabrechnung für Portal-Erweiterungen ausstellt:
// HS256, iss = Portal-Host, aud = Erweiterungs-ID, sub = Mitglieds-ID, eeg_id,
// member_no, iat, exp (5 min), jti. Bewusst ohne Fremdbibliothek.

type memberToken struct {
	Issuer   string `json:"iss"`
	Subject  string `json:"sub"`
	EegID    string `json:"eeg_id"`
	MemberNo string `json:"member_no"`
	IssuedAt int64  `json:"iat"`
	Expires  int64  `json:"exp"`
	Audience []string
}

// aud darf String oder Liste sein.
type rawClaims struct {
	memberToken
	Aud json.RawMessage `json:"aud"`
}

var errToken = errors.New("ungültiges Token")

const clockSkew = 60 * time.Second

func b64(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

func parseClaims(tok string) (header map[string]any, claims memberToken, signingInput string, sig []byte, err error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || len(tok) > 4096 {
		return nil, claims, "", nil, errToken
	}
	hb, err1 := b64(parts[0])
	cb, err2 := b64(parts[1])
	sig, err3 := b64(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, claims, "", nil, errToken
	}
	if json.Unmarshal(hb, &header) != nil {
		return nil, claims, "", nil, errToken
	}
	var rc rawClaims
	if json.Unmarshal(cb, &rc) != nil {
		return nil, claims, "", nil, errToken
	}
	claims = rc.memberToken
	if len(rc.Aud) > 0 {
		var one string
		var many []string
		if json.Unmarshal(rc.Aud, &one) == nil {
			claims.Audience = []string{one}
		} else if json.Unmarshal(rc.Aud, &many) == nil {
			claims.Audience = many
		} else {
			return nil, claims, "", nil, errToken
		}
	}
	return header, claims, parts[0] + "." + parts[1], sig, nil
}

// verifyToken prüft das Token und liefert die passende EEG-Konfiguration.
func verifyToken(cfg *Config, tok string, now time.Time) (*EEGConfig, memberToken, error) {
	header, claims, input, sig, err := parseClaims(tok)
	if err != nil {
		return nil, claims, err
	}
	if alg, _ := header["alg"].(string); alg != "HS256" {
		return nil, claims, errToken
	}
	if len(claims.Audience) != 1 {
		return nil, claims, errToken
	}
	eeg := cfg.eegByExtension(claims.Audience[0])
	if eeg == nil {
		return nil, claims, errToken
	}
	mac := hmac.New(sha256.New, []byte(eeg.Secret))
	mac.Write([]byte(input))
	if !hmac.Equal(mac.Sum(nil), sig) {
		return nil, claims, errToken
	}
	if claims.Expires == 0 || now.After(time.Unix(claims.Expires, 0).Add(clockSkew)) {
		return nil, claims, errToken
	}
	if claims.IssuedAt != 0 && time.Unix(claims.IssuedAt, 0).After(now.Add(clockSkew)) {
		return nil, claims, errToken
	}
	if eeg.Issuer != "" && claims.Issuer != eeg.Issuer {
		return nil, claims, errToken
	}
	if strings.ToLower(claims.EegID) != eeg.EegID {
		return nil, claims, errToken
	}
	claims.MemberNo = strings.TrimSpace(claims.MemberNo)
	if claims.MemberNo == "" {
		return nil, claims, errToken
	}
	return eeg, claims, nil
}
