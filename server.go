package main

import (
	"embed"
	"encoding/json"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

type Server struct {
	cfg      *Config
	store    *Store
	log      *slog.Logger
	index    *template.Template
	pdfjsDir string
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(webFS, "web")
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.Handle("GET /pdfjs/", http.StripPrefix("/pdfjs/", http.FileServer(noDirFS{http.Dir(s.pdfjsDir)})))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/belege", s.handleList)
	mux.HandleFunc("GET /api/belege/{nummer}/pdf", s.handlePDF)
	return s.securityHeaders(mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	ancestors := strings.Join(s.cfg.PortalOrigins, " ")
	csp := "default-src 'self'; script-src 'self'; worker-src 'self' blob:; style-src 'self'; " +
		"img-src 'self' data: blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
		"form-action 'none'; frame-ancestors " + ancestors
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if strings.HasSuffix(r.URL.Path, ".mjs") {
			h.Set("Content-Type", "text/javascript; charset=utf-8")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	origins, _ := json.Marshal(s.cfg.PortalOrigins)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	s.index.Execute(w, map[string]any{"Origins": string(origins)})
}

// auth prüft das Bearer-Token und liefert EEG und Mitgliedsnummer.
func (s *Server) auth(w http.ResponseWriter, r *http.Request) (*EEGConfig, string, bool) {
	h := r.Header.Get("Authorization")
	tok, ok := strings.CutPrefix(h, "Bearer ")
	if !ok {
		jsonErr(w, http.StatusUnauthorized, "nicht angemeldet")
		return nil, "", false
	}
	eeg, claims, err := verifyToken(s.cfg, strings.TrimSpace(tok), time.Now())
	if err != nil {
		jsonErr(w, http.StatusUnauthorized, "Anmeldung abgelaufen oder ungültig")
		return nil, "", false
	}
	return eeg, claims.MemberNo, true
}

type belegOut struct {
	Nummer     string `json:"nummer"`
	Art        string `json:"art"`
	Datum      string `json:"datum"`
	Von        string `json:"von"`
	Bis        string `json:"bis"`
	BetragCent int64  `json:"betrag_cent"`
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	eeg, member, ok := s.auth(w, r)
	if !ok {
		return
	}
	list := s.store.ForMember(eeg.Key, member)
	out := make([]belegOut, 0, len(list))
	for _, b := range list {
		out = append(out, belegOut{b.Nummer, b.Art, b.Datum, b.Von, b.Bis, b.BetragCent})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"eeg": eeg.Name, "mitglied": member, "belege": out})
}

func (s *Server) handlePDF(w http.ResponseWriter, r *http.Request) {
	eeg, member, ok := s.auth(w, r)
	if !ok {
		return
	}
	nr := r.PathValue("nummer")
	b, found := s.store.Get(eeg.Key, nr)
	if !found || b.Mitglied != member || !reSafeNr.MatchString(nr) {
		jsonErr(w, http.StatusNotFound, "Beleg nicht gefunden")
		return
	}
	f, err := os.Open(s.store.pdfPath(eeg.Key, nr))
	if err != nil {
		jsonErr(w, http.StatusNotFound, "Beleg nicht gefunden")
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

func jsonErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// noDirFS verhindert Verzeichnislisten.
type noDirFS struct{ fs http.FileSystem }

func (n noDirFS) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err == nil && st.IsDir() {
		f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}
