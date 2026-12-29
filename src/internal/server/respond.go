package server

import (
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"html"
	"io/fs"
	"math"
	"net/http"
	"path"
	"strconv"
	"strings"
)

func marshalJSON(payload any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func acceptsGzip(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip")
}

func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer, err := gzip.NewWriterLevel(&buf, gzip.DefaultCompression)
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write(data); err != nil {
		writer.Close()
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) writeResponse(w http.ResponseWriter, r *http.Request, status int, body []byte,
	contentType, cache string, extra map[string]string, compressAllowed bool, etag string) {
	headers := w.Header()
	headers.Set("Content-Type", contentType)
	headers.Set("Cache-Control", cache)
	headers.Set("Access-Control-Allow-Origin", "*")
	headers.Set("X-Content-Type-Options", "nosniff")
	if etag != "" {
		headers.Set("ETag", etag)
	}
	for key, value := range extra {
		headers.Set(key, value)
	}
	if compressAllowed && len(body) >= 1024 && acceptsGzip(r) {
		if compressed, err := gzipBytes(body); err == nil {
			body = compressed
			headers.Set("Content-Encoding", "gzip")
			headers.Set("Vary", "Accept-Encoding")
		} else {
			s.logLine("gzip error: %v", err)
		}
	}
	headers.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (s *Server) writeNotModified(w http.ResponseWriter, etag, cache string) {
	headers := w.Header()
	headers.Set("ETag", etag)
	headers.Set("Cache-Control", cache)
	headers.Set("Access-Control-Allow-Origin", "*")
	w.WriteHeader(http.StatusNotModified)
}

func (s *Server) writeRedirect(w http.ResponseWriter, location string) {
	headers := w.Header()
	headers.Set("Location", location)
	headers.Set("Access-Control-Allow-Origin", "*")
	headers.Set("Content-Length", "0")
	w.WriteHeader(http.StatusMovedPermanently)
}

func (s *Server) writeOptions(w http.ResponseWriter) {
	headers := w.Header()
	headers.Set("Access-Control-Allow-Origin", "*")
	headers.Set("Access-Control-Allow-Methods", "GET, POST, HEAD, OPTIONS")
	headers.Set("Access-Control-Allow-Headers", "Content-Type, X-Auth-Token, Authorization")
	headers.Set("Content-Length", "0")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) sendJSON(w http.ResponseWriter, r *http.Request, status int, payload any) {
	body, err := marshalJSON(normalizeJSON(payload))
	if err != nil {
		s.logLine("json encode error: %v", err)
		body = []byte(`{"matched":false,"error":"json encode error"}`)
	}
	s.writeResponse(w, r, status, body, "application/json; charset=utf-8", "no-store", nil, true, "")
}

// jsonFloat reproduces Python's JSON encoding for floats: an integral float
// still carries a trailing ".0".
type jsonFloat float64

func (f jsonFloat) MarshalJSON() ([]byte, error) {
	value := float64(f)
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return []byte("null"), nil
	}
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return []byte(text), nil
}

func normalizeJSON(value any) any {
	switch v := value.(type) {
	case float64:
		return jsonFloat(v)
	case *float64:
		if v == nil {
			return nil
		}
		return jsonFloat(*v)
	case map[string]any:
		for key, item := range v {
			v[key] = normalizeJSON(item)
		}
		return v
	case []any:
		for i, item := range v {
			v[i] = normalizeJSON(item)
		}
		return v
	default:
		return v
	}
}

func (s *Server) sendError(w http.ResponseWriter, r *http.Request, status int, message string) {
	s.sendJSON(w, r, status, map[string]any{"matched": false, "error": message})
}

func contentTypeForName(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css"
	case ".js", ".mjs":
		return "text/javascript"
	case ".json":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".txt":
		return "text/plain"
	default:
		return "application/octet-stream"
	}
}

func compressibleContentType(contentType string) bool {
	base := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if strings.HasPrefix(base, "text/") {
		return true
	}
	switch base {
	case "application/javascript", "application/json":
		return true
	}
	return strings.HasPrefix(base, "image/svg")
}

func etagFor(data []byte) string {
	sum := sha1.Sum(data)
	return `W/"` + hex.EncodeToString(sum[:]) + `"`
}

func (s *Server) serveFileData(w http.ResponseWriter, r *http.Request, data []byte,
	contentType, cache string, etag string, extra map[string]string, compressAllowed bool) {
	if etag != "" && r.Header.Get("If-None-Match") == etag {
		s.writeNotModified(w, etag, cache)
		return
	}
	s.writeResponse(w, r, http.StatusOK, data, contentType, cache, extra, compressAllowed, etag)
}

func (s *Server) readWebFile(rel string) ([]byte, string, bool) {
	if s.webFS == nil {
		return nil, "", false
	}
	clean := path.Clean(rel)
	if clean == "." || strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, "/") {
		return nil, "", false
	}
	data, err := fs.ReadFile(s.webFS, path.Join(s.webRoot, clean))
	if err != nil {
		return nil, "", false
	}
	return data, contentTypeForName(clean), true
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request, rel string) {
	data, contentType, ok := s.readWebFile(rel)
	if !ok {
		s.sendError(w, r, http.StatusNotFound, "file not found")
		return
	}
	s.serveFileData(w, r, data, contentType, "no-cache", etagFor(data), nil,
		compressibleContentType(contentType))
}

func (s *Server) serveHTML(w http.ResponseWriter, r *http.Request, name string) {
	data, _, ok := s.readWebFile(name)
	if !ok {
		s.sendError(w, r, http.StatusNotFound, "file not found")
		return
	}
	token, err := s.auth.AdminToken()
	if err != nil {
		s.logLine("admin token error: %v", err)
		token = ""
	}
	text := strings.ReplaceAll(string(data), "__ADMIN_TOKEN__", html.EscapeString(token))
	s.writeResponse(w, r, http.StatusOK, []byte(text), "text/html; charset=utf-8",
		"no-cache", nil, true, "")
}

func (s *Server) serveFavicon(w http.ResponseWriter, r *http.Request) {
	data, contentType, ok := s.readWebFile("placeholder.svg")
	if !ok {
		s.sendError(w, r, http.StatusNotFound, "file not found")
		return
	}
	s.serveFileData(w, r, data, contentType, "max-age=3600", etagFor(data), nil,
		compressibleContentType(contentType))
}

func allDigits(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

func (s *Server) serveImage(w http.ResponseWriter, r *http.Request, filename string) {
	if strings.ContainsAny(filename, `/\`) {
		s.sendError(w, r, http.StatusNotFound, "not found")
		return
	}
	ext := path.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	lowerExt := strings.ToLower(ext)
	switch lowerExt {
	case ".png", ".webp", ".jpg", ".jpeg", ".gif", ".bmp", ".tif", ".tiff":
	default:
		s.sendError(w, r, http.StatusNotFound, "not found")
		return
	}
	if !allDigits(stem) {
		s.sendError(w, r, http.StatusNotFound, "not found")
		return
	}
	asset, found, err := s.store.ReadAsset(filename)
	if err != nil {
		s.logLine("asset read error: %v", err)
	}
	if found && asset != nil {
		contentType := asset.Mime
		if contentType == "" {
			contentType = contentTypeForName(filename)
		}
		etag := `W/"` + asset.SHA256 + `"`
		s.serveFileData(w, r, asset.Data, contentType, "no-cache", etag, nil,
			compressibleContentType(contentType))
		return
	}
	s.writeResponse(w, r, http.StatusOK, s.placeholder, "image/svg+xml", "no-store",
		map[string]string{"X-Placeholder": "1"}, false, "")
}
