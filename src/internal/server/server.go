// Package server implements the HTTP API, embedded web UI and static assets.
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/sherry0429/summonerswarwiki/src/internal/auth"
	"github.com/sherry0429/summonerswarwiki/src/internal/imgutil"
	"github.com/sherry0429/summonerswarwiki/src/internal/store"
)

// Options configures the HTTP server.
type Options struct {
	Store          *store.Store
	Auth           *auth.Auth
	WebFS          fs.FS
	WebRoot        string
	PlaceholderSVG []byte
	BasePath       string
	Logf           func(string)
}

// Server routes API, page and asset requests.
type Server struct {
	store       *store.Store
	auth        *auth.Auth
	webFS       fs.FS
	webRoot     string
	placeholder []byte
	basePath    string
	logf        func(string)
}

// NormalizeBasePath normalises a reverse-proxy sub-path, e.g. "swapii/" ->
// "/swapii".
func NormalizeBasePath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	return strings.TrimRight(value, "/")
}

// New creates a Server.
func New(opts Options) *Server {
	if opts.Logf == nil {
		opts.Logf = func(string) {}
	}
	webRoot := opts.WebRoot
	if webRoot == "" {
		webRoot = "web"
	}
	placeholder := opts.PlaceholderSVG
	if len(placeholder) == 0 && opts.WebFS != nil {
		if data, err := fs.ReadFile(opts.WebFS, webRoot+"/placeholder.svg"); err == nil {
			placeholder = data
		}
	}
	if len(placeholder) == 0 {
		placeholder = []byte(store.DefaultPlaceholderSVG)
	}
	return &Server{
		store:       opts.Store,
		auth:        opts.Auth,
		webFS:       opts.WebFS,
		webRoot:     webRoot,
		placeholder: placeholder,
		basePath:    NormalizeBasePath(opts.BasePath),
		logf:        opts.Logf,
	}
}

func (s *Server) logLine(format string, args ...any) {
	s.logf(fmt.Sprintf(format, args...))
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.status = status
	w.wrote = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(data []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	recorder := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	s.route(recorder, r)
	path := r.URL.Path
	if strings.HasPrefix(path, "/api/") || r.Method == http.MethodPost || r.Method == http.MethodPut {
		host := r.RemoteAddr
		if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			host = h
		}
		s.logLine("%s %s %s → %d", host, r.Method, path, recorder.status)
	}
}

func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		s.writeOptions(w)
		return
	}
	routePath := r.URL.Path
	if s.basePath != "" {
		if routePath == s.basePath {
			location := s.basePath + "/"
			if r.URL.RawQuery != "" {
				location += "?" + r.URL.RawQuery
			}
			s.writeRedirect(w, location)
			return
		}
		if strings.HasPrefix(routePath, s.basePath+"/") {
			routePath = routePath[len(s.basePath):]
		}
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.routeGet(w, r, routePath)
	case http.MethodPost:
		s.routePost(w, r, routePath)
	case http.MethodPut:
		s.routeWrite(w, r, routePath, http.MethodPut)
	case http.MethodDelete:
		s.routeWrite(w, r, routePath, http.MethodDelete)
	default:
		s.sendError(w, r, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) routeGet(w http.ResponseWriter, r *http.Request, routePath string) {
	switch {
	case routePath == "/":
		s.serveHTML(w, r, "index.html")
		return
	case routePath == "/list" || routePath == "/list.html":
		s.serveHTML(w, r, "list.html")
		return
	case routePath == "/list/":
		s.writeRedirect(w, s.basePath+"/list")
		return
	case routePath == "/admin" || routePath == "/admin.html":
		s.serveHTML(w, r, "admin.html")
		return
	case routePath == "/admin/":
		s.writeRedirect(w, s.basePath+"/admin")
		return
	case strings.HasPrefix(routePath, "/static/"):
		s.serveStatic(w, r, strings.TrimPrefix(routePath, "/static/"))
		return
	case strings.HasPrefix(routePath, "/images/"):
		s.serveImage(w, r, strings.TrimPrefix(routePath, "/images/"))
		return
	case strings.HasPrefix(routePath, "/api/"):
		if !s.requireAuth(w, r) {
			return
		}
		if strings.HasPrefix(routePath, "/api/admin/") {
			s.routeAdmin(w, r, routePath, http.MethodGet)
			return
		}
		switch routePath {
		case "/api/search":
			params := parseQueryParams(r.URL.RawQuery)
			s.handleSearch(w, r, searchRequestFromValues(params))
		case "/api/monsters":
			s.handleList(w, r, parseQueryParams(r.URL.RawQuery))
		case "/api/status":
			status := s.store.Status()
			status["ok"] = true
			s.sendJSON(w, r, http.StatusOK, status)
		default:
			s.sendError(w, r, http.StatusNotFound, "not found")
		}
		return
	case routePath == "/favicon.ico":
		s.serveFavicon(w, r)
		return
	default:
		s.sendError(w, r, http.StatusNotFound, "not found")
	}
}

func (s *Server) routePost(w http.ResponseWriter, r *http.Request, routePath string) {
	if strings.HasPrefix(routePath, "/api/") {
		if !s.requireAuth(w, r) {
			return
		}
	}
	if strings.HasPrefix(routePath, "/api/admin/") {
		s.routeAdmin(w, r, routePath, http.MethodPost)
		return
	}
	switch routePath {
	case "/api/reload":
		if _, ok := s.readBody(w, r); !ok {
			return
		}
		if err := s.store.Rebuild(); err != nil {
			s.logLine("reload error: %v", err)
			s.sendError(w, r, http.StatusInternalServerError, "重建索引失败: "+err.Error())
			return
		}
		status := s.store.Status()
		status["ok"] = true
		s.sendJSON(w, r, http.StatusOK, status)
	case "/api/search":
		s.handlePostSearch(w, r)
	default:
		s.sendError(w, r, http.StatusNotFound, "not found")
	}
}

func (s *Server) routeWrite(w http.ResponseWriter, r *http.Request, routePath, method string) {
	if strings.HasPrefix(routePath, "/api/") {
		if !s.requireAuth(w, r) {
			return
		}
	}
	if strings.HasPrefix(routePath, "/api/admin/") {
		s.routeAdmin(w, r, routePath, method)
		return
	}
	s.sendError(w, r, http.StatusMethodNotAllowed, "method not allowed")
}

func requestToken(r *http.Request) string {
	if token := r.Header.Get("X-Auth-Token"); token != "" {
		return strings.TrimSpace(token)
	}
	authorization := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(authorization), "bearer ") {
		return strings.TrimSpace(authorization[7:])
	}
	return ""
}

func (s *Server) requireAuth(w http.ResponseWriter, r *http.Request) bool {
	valid, err := s.auth.Validate(requestToken(r))
	if err != nil {
		s.logLine("auth error: %v", err)
		s.sendError(w, r, http.StatusInternalServerError, "服务器内部错误: "+err.Error())
		return false
	}
	if !valid {
		s.sendError(w, r, http.StatusUnauthorized, "unauthorized")
		return false
	}
	return true
}

func (s *Server) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.ContentLength > int64(imgutil.MaxBody) {
		s.sendError(w, r, http.StatusRequestEntityTooLarge, "request body is too large")
		return nil, false
	}
	reader := http.MaxBytesReader(w, r.Body, int64(imgutil.MaxBody))
	data, err := io.ReadAll(reader)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.sendError(w, r, http.StatusRequestEntityTooLarge, "request body is too large")
		} else {
			s.sendError(w, r, http.StatusBadRequest, "incomplete request body")
		}
		return nil, false
	}
	return data, true
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request, req store.SearchRequest) {
	status, payload, err := s.store.Search(req)
	if err != nil {
		s.logLine("search error: %v", err)
		s.sendError(w, r, http.StatusInternalServerError, "服务器内部错误: "+err.Error())
		return
	}
	s.sendJSON(w, r, status, payload)
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request, values url.Values) {
	payload, err := s.store.List(listOptionsFromValues(values))
	if err != nil {
		s.logLine("list error: %v", err)
		s.sendError(w, r, http.StatusInternalServerError, "服务器内部错误: "+err.Error())
		return
	}
	s.sendJSON(w, r, http.StatusOK, payload)
}

func (s *Server) handlePostSearch(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.readBody(w, r)
	if !ok {
		return
	}
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if strings.HasPrefix(contentType, "image/") || contentType == "application/octet-stream" ||
		contentType == "binary/octet-stream" {
		params := parseQueryParams(r.URL.RawQuery)
		req := store.SearchRequest{
			RawImage:       raw,
			Embed:          parseBoolEmbed(firstParam(params, "embed_images")),
			TopK:           parseTopK(firstParam(params, "top_k")),
			NightmareLimit: parseNightmareLimit(firstParam(params, "nightmare_limit", "nightmare_top")),
		}
		s.handleSearch(w, r, req)
		return
	}
	if !utf8.Valid(raw) {
		s.handleSearch(w, r, store.SearchRequest{
			RawImage:       raw,
			Embed:          "all",
			TopK:           8,
			NightmareLimit: 3,
		})
		return
	}
	text := string(raw)
	if contentType == "application/x-www-form-urlencoded" {
		values, _ := url.ParseQuery(text)
		s.handleSearch(w, r, searchRequestFromValues(values))
		return
	}
	var data map[string]any
	if strings.TrimSpace(text) == "" {
		data = map[string]any{}
	} else {
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			s.sendError(w, r, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		var trailing any
		if err := decoder.Decode(&trailing); err != io.EOF {
			if err != nil {
				s.sendError(w, r, http.StatusBadRequest, "invalid JSON: "+err.Error())
			} else {
				s.sendError(w, r, http.StatusBadRequest, "invalid JSON: extra data")
			}
			return
		}
		object, ok := value.(map[string]any)
		if !ok {
			s.sendError(w, r, http.StatusBadRequest, "JSON body must be an object")
			return
		}
		data = object
	}
	s.handleSearch(w, r, searchRequestFromJSON(data))
}
