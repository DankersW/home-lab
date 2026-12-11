// Package web serves the htmx-driven HTML interface. Pages are full documents;
// mutations on the trip page answer with the re-rendered trip body fragment.
package web

import (
	"bytes"
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/DankersW/home-lab/containers/packing/internal/store"
)

//go:embed templates/*.gohtml
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

const maxFormBytes = 64 << 10

var pageNames = []string{"home", "trip", "trip_form", "presets", "preset"}

type Server struct {
	store       *store.Store
	logger      *slog.Logger
	requireAuth bool
	fragments   *template.Template
	pages       map[string]*template.Template
}

// New parses the embedded templates once. Each page gets its own clone of the
// shared layout so every page can define its own "content" block.
func New(s *store.Store, logger *slog.Logger, requireAuth bool) (*Server, error) {
	assets, err := hashAssets(staticFS, "static")
	if err != nil {
		return nil, err
	}
	base, err := template.New("").Funcs(templateFuncs(assets)).
		ParseFS(templateFS, "templates/layout.gohtml", "templates/partials.gohtml")
	if err != nil {
		return nil, err
	}
	pages := make(map[string]*template.Template, len(pageNames))
	for _, name := range pageNames {
		clone, err := base.Clone()
		if err != nil {
			return nil, err
		}
		if pages[name], err = clone.ParseFS(templateFS, "templates/"+name+".gohtml"); err != nil {
			return nil, err
		}
	}
	return &Server{store: s, logger: logger, requireAuth: requireAuth, fragments: base, pages: pages}, nil
}

func (s *Server) Handler() http.Handler {
	app := http.NewServeMux()
	app.HandleFunc("GET /{$}", s.home)

	app.HandleFunc("GET /trips/new", s.newTrip)
	app.HandleFunc("POST /trips", s.createTrip)
	app.HandleFunc("GET /trips/{trip}", s.showTrip)
	app.HandleFunc("GET /trips/{trip}/edit", s.editTrip)
	app.HandleFunc("POST /trips/{trip}", s.updateTrip)
	app.HandleFunc("POST /trips/{trip}/delete", s.deleteTrip)
	app.HandleFunc("GET /trips/{trip}/body", s.tripBody)
	app.HandleFunc("POST /trips/{trip}/presets", s.importPresets)
	app.HandleFunc("POST /trips/{trip}/sections", s.addSection)
	app.HandleFunc("POST /trips/{trip}/sections/{section}/delete", s.deleteSection)
	app.HandleFunc("POST /trips/{trip}/sections/{section}/items", s.addItem)
	app.HandleFunc("POST /trips/{trip}/items/{item}/packed", s.setPacked)
	app.HandleFunc("POST /trips/{trip}/items/{item}/delete", s.deleteItem)

	app.HandleFunc("GET /presets", s.listPresets)
	app.HandleFunc("POST /presets", s.createPreset)
	app.HandleFunc("GET /presets/{preset}", s.showPreset)
	app.HandleFunc("POST /presets/{preset}", s.updatePreset)
	app.HandleFunc("POST /presets/{preset}/delete", s.deletePreset)
	app.HandleFunc("POST /presets/{preset}/subpresets", s.createSubPreset)
	app.HandleFunc("POST /presets/{preset}/items", s.addPresetItem)
	app.HandleFunc("POST /presets/{preset}/items/{item}/delete", s.deletePresetItem)

	root := http.NewServeMux()
	root.HandleFunc("GET /healthz", s.health)
	root.Handle("GET /static/", cacheStatic(http.FileServerFS(staticFS)))
	root.Handle("/", s.requireAccess(http.NewCrossOriginProtection().Handler(limitBody(app))))
	return recoverPanics(s.logger, logRequests(s.logger, securityHeaders(root)))
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.logger.Error("health check", "err", err)
		http.Error(w, "database unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if _, err := w.Write([]byte("ok")); err != nil {
		s.logger.Warn("write health response", "err", err)
	}
}

func (s *Server) renderPage(w http.ResponseWriter, status int, page string, data any) {
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, "layout", data); err != nil {
		s.logger.Error("render page", "page", page, "err", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	s.write(w, status, &buf)
}

// renderFragments concatenates fragments, e.g. the trip body plus an
// out-of-band toast.
func (s *Server) renderFragments(w http.ResponseWriter, fragments ...fragment) {
	var buf bytes.Buffer
	for _, f := range fragments {
		if err := s.fragments.ExecuteTemplate(&buf, f.name, f.data); err != nil {
			s.logger.Error("render fragment", "fragment", f.name, "err", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return
		}
	}
	s.write(w, http.StatusOK, &buf)
}

type fragment struct {
	name string
	data any
}

func (s *Server) write(w http.ResponseWriter, status int, buf *bytes.Buffer) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if _, err := buf.WriteTo(w); err != nil {
		s.logger.Warn("write response", "err", err)
	}
}

// fail answers an htmx request: 404 for missing entities, 422 with a
// user-facing message for validation errors, 500 otherwise. static/app.js
// shows the response text as a toast.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	message, isValidation := validationMessage(err)
	switch {
	case errors.Is(err, store.ErrNotFound):
		http.Error(w, "That no longer exists. Reload the page.", http.StatusNotFound)
	case isValidation:
		http.Error(w, message, http.StatusUnprocessableEntity)
	default:
		s.logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		http.Error(w, "Something went wrong.", http.StatusInternalServerError)
	}
}

func redirect(w http.ResponseWriter, r *http.Request, url string) {
	http.Redirect(w, r, url, http.StatusSeeOther)
}

func pathID(r *http.Request, name string) (int64, error) {
	return parseID(r.PathValue(name))
}

// parseID treats a malformed id like an unknown one.
func parseID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, store.ErrNotFound
	}
	return id, nil
}

// validationMessage extracts the user-facing message of a validation error.
func validationMessage(err error) (string, bool) {
	var validationErr store.ValidationError
	if errors.As(err, &validationErr) {
		return validationErr.Message, true
	}
	return "", false
}

// formIDs parses repeated numeric form values, ignoring blanks.
func formIDs(r *http.Request, key string) ([]int64, error) {
	if err := r.ParseForm(); err != nil {
		return nil, store.ValidationError{Message: "Invalid form."}
	}
	var ids []int64
	for _, value := range r.Form[key] {
		if value == "" {
			continue
		}
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return nil, store.ValidationError{Message: "Invalid selection."}
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// formItem reads name, quantity, person and, for undo, packed and position.
func formItem(r *http.Request) (store.Item, error) {
	item := store.Item{
		Name:     r.FormValue("name"),
		Person:   r.FormValue("person"),
		IsPacked: r.FormValue("packed") == "true",
	}
	var err error
	if item.Quantity, err = formInt(r, "quantity"); err != nil {
		return store.Item{}, store.ValidationError{Message: "Quantity must be a number."}
	}
	if item.Position, err = formInt(r, "position"); err != nil {
		return store.Item{}, store.ValidationError{Message: "Invalid position."}
	}
	return item, nil
}

func formInt(r *http.Request, key string) (int, error) {
	value := r.FormValue(key)
	if value == "" {
		return 0, nil
	}
	return strconv.Atoi(value)
}
