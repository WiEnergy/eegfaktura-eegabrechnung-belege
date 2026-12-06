package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// Config wird aus einer JSON-Datei gelesen (Standard: /config/config.json).
type Config struct {
	Listen              string      `json:"listen"`
	DataDir             string      `json:"data_dir"`
	PortalOrigins       []string    `json:"portal_origins"`
	ScanIntervalSeconds int         `json:"scan_interval_seconds"`
	EEGs                []EEGConfig `json:"eegs"`
}

// EEGConfig beschreibt eine Gemeinschaft = eine Portal-Erweiterung in eegabrechnung.
type EEGConfig struct {
	Key         string `json:"key"`          // Verzeichnisname, z. B. "fichtengasse"
	Name        string `json:"name"`         // Anzeigename
	EegID       string `json:"eeg_id"`       // UUID der EEG in eegabrechnung (Claim eeg_id)
	ExtensionID string `json:"extension_id"` // UUID der Portal-Erweiterung (Claim aud)
	Secret      string `json:"secret"`       // Schlüssel der Erweiterung (oder secret_env)
	SecretEnv   string `json:"secret_env"`   // Name einer Umgebungsvariable mit dem Schlüssel
	Issuer      string `json:"issuer"`       // optional: erwarteter iss (Portal-Host)
}

var keyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func loadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.DataDir == "" {
		c.DataDir = "/data"
	}
	if c.ScanIntervalSeconds <= 0 {
		c.ScanIntervalSeconds = 60
	}
	if len(c.PortalOrigins) == 0 {
		return nil, errors.New("config: portal_origins fehlt")
	}
	for i, o := range c.PortalOrigins {
		u, err := url.Parse(o)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" && u.Path != "/" {
			return nil, fmt.Errorf("config: portal_origins[%d] muss https://host sein: %q", i, o)
		}
		c.PortalOrigins[i] = u.Scheme + "://" + u.Host
	}
	if len(c.EEGs) == 0 {
		return nil, errors.New("config: keine eegs eingetragen")
	}
	seenKey, seenExt := map[string]bool{}, map[string]bool{}
	for i := range c.EEGs {
		e := &c.EEGs[i]
		if !keyRe.MatchString(e.Key) {
			return nil, fmt.Errorf("config: eegs[%d].key ungültig (a-z, 0-9, - und _): %q", i, e.Key)
		}
		if e.ExtensionID == "" || e.EegID == "" {
			return nil, fmt.Errorf("config: eegs[%d] braucht extension_id und eeg_id", i)
		}
		e.ExtensionID = strings.ToLower(e.ExtensionID)
		e.EegID = strings.ToLower(e.EegID)
		if e.Secret == "" && e.SecretEnv != "" {
			e.Secret = os.Getenv(e.SecretEnv)
		}
		if len(e.Secret) < 16 {
			return nil, fmt.Errorf("config: eegs[%d] (%s): Schlüssel fehlt oder zu kurz", i, e.Key)
		}
		if seenKey[e.Key] || seenExt[e.ExtensionID] {
			return nil, fmt.Errorf("config: eegs[%d]: key oder extension_id doppelt", i)
		}
		seenKey[e.Key], seenExt[e.ExtensionID] = true, true
		if e.Name == "" {
			e.Name = e.Key
		}
	}
	return &c, nil
}

func (c *Config) eegByExtension(id string) *EEGConfig {
	for i := range c.EEGs {
		if c.EEGs[i].ExtensionID == strings.ToLower(id) {
			return &c.EEGs[i]
		}
	}
	return nil
}
