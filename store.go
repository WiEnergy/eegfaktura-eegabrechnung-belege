package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// Store hält pro EEG die Belege (index.json + PDFs unter data/belege/<key>/).
type Store struct {
	dir string
	mu  sync.RWMutex
	idx map[string]map[string]Beleg // key -> nummer -> beleg
}

func newStore(dataDir string, cfg *Config) (*Store, error) {
	s := &Store{dir: filepath.Join(dataDir, "belege"), idx: map[string]map[string]Beleg{}}
	for _, e := range cfg.EEGs {
		d := filepath.Join(s.dir, e.Key)
		if err := os.MkdirAll(d, 0o750); err != nil {
			return nil, err
		}
		m := map[string]Beleg{}
		b, err := os.ReadFile(filepath.Join(d, "index.json"))
		if err == nil {
			var list []Beleg
			if err := json.Unmarshal(b, &list); err != nil {
				return nil, errors.New("index.json beschädigt: " + d)
			}
			for _, x := range list {
				m[x.Nummer] = x
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		s.idx[e.Key] = m
	}
	return s, nil
}

// ForMember liefert die Belege eines Mitglieds, neueste zuerst.
func (s *Store) ForMember(key, member string) []Beleg {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []Beleg{}
	for _, b := range s.idx[key] {
		if b.Mitglied == member {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Von != out[j].Von {
			return out[i].Von > out[j].Von
		}
		if out[i].Datum != out[j].Datum {
			return out[i].Datum > out[j].Datum
		}
		return out[i].Nummer > out[j].Nummer
	})
	return out
}

func (s *Store) Get(key, nummer string) (Beleg, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.idx[key][nummer]
	return b, ok
}

func (s *Store) pdfPath(key, nummer string) string {
	return filepath.Join(s.dir, key, nummer+".pdf")
}

// Put speichert PDF und Indexeintrag. Liefert "neu", "unverändert" oder "ersetzt".
func (s *Store) Put(key string, b Beleg, pdf []byte) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.idx[key][b.Nummer]
	if exists && old.SHA256 == b.SHA256 && old.Mitglied == b.Mitglied {
		return "unverändert", nil
	}
	if err := writeAtomic(s.pdfPath(key, b.Nummer), pdf, 0o640); err != nil {
		return "", err
	}
	s.idx[key][b.Nummer] = b
	if err := s.saveLocked(key); err != nil {
		return "", err
	}
	if exists {
		return "ersetzt", nil
	}
	return "neu", nil
}

func (s *Store) Count(key string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.idx[key])
}

func (s *Store) saveLocked(key string) error {
	list := make([]Beleg, 0, len(s.idx[key]))
	for _, b := range s.idx[key] {
		list = append(list, b)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Nummer < list[j].Nummer })
	b, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, key, "index.json"), b, 0o640)
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	os.Chmod(tmp.Name(), perm)
	return os.Rename(tmp.Name(), path)
}
