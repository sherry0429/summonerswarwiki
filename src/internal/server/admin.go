package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/sherry0429/summonerswarwiki/src/internal/imgutil"
	"github.com/sherry0429/summonerswarwiki/src/internal/store"
)

func (s *Server) sendAdminError(w http.ResponseWriter, r *http.Request, status int, message string) {
	s.sendJSON(w, r, status, map[string]any{"ok": false, "error": message})
}

func (s *Server) handleAdminError(w http.ResponseWriter, r *http.Request, err error) {
	var adminErr *store.AdminError
	if errors.As(err, &adminErr) {
		s.sendAdminError(w, r, adminErr.Status, adminErr.Message)
		return
	}
	s.logLine("admin error: %v", err)
	s.sendAdminError(w, r, http.StatusInternalServerError, "服务器内部错误: "+err.Error())
}

func (s *Server) readAdminJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	raw, ok := s.readBody(w, r)
	if !ok {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(target); err != nil {
		s.sendAdminError(w, r, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err != nil {
			s.sendAdminError(w, r, http.StatusBadRequest, "invalid JSON: "+err.Error())
		} else {
			s.sendAdminError(w, r, http.StatusBadRequest, "invalid JSON: extra data")
		}
		return false
	}
	return true
}

func parseAdminInt(value string, fallback int) (int, bool) {
	if value == "" {
		return fallback, true
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, false
	}
	return number, true
}

func (s *Server) routeAdmin(w http.ResponseWriter, r *http.Request, routePath, method string) {
	rest := strings.Trim(strings.TrimPrefix(routePath, "/api/admin/"), "/")
	if rest == "" {
		s.sendAdminError(w, r, http.StatusNotFound, "not found")
		return
	}
	parts := strings.Split(rest, "/")
	switch parts[0] {
	case "lookups":
		if method != http.MethodGet || len(parts) != 1 {
			s.adminMethodNotAllowed(w, r, method, http.MethodGet)
			return
		}
		payload, err := s.store.AdminLookups()
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		payload["ok"] = true
		s.sendJSON(w, r, http.StatusOK, payload)
	case "monsters":
		s.adminMonsters(w, r, parts, method)
	case "nightmare":
		s.adminNightmare(w, r, parts, method)
	case "tags":
		s.adminTags(w, r, parts, method)
	case "families":
		s.adminFamilies(w, r, parts, method)
	default:
		s.sendAdminError(w, r, http.StatusNotFound, "not found")
	}
}

func (s *Server) adminMethodNotAllowed(w http.ResponseWriter, r *http.Request, got, want string) {
	s.sendAdminError(w, r, http.StatusMethodNotAllowed, "method not allowed")
}

func (s *Server) adminMonsters(w http.ResponseWriter, r *http.Request, parts []string, method string) {
	switch {
	case len(parts) == 1 && method == http.MethodGet:
		values := r.URL.Query()
		limit, ok := parseAdminInt(values.Get("limit"), 50)
		if !ok {
			s.sendAdminError(w, r, http.StatusBadRequest, "limit 必须是整数")
			return
		}
		offset, ok := parseAdminInt(values.Get("offset"), 0)
		if !ok {
			s.sendAdminError(w, r, http.StatusBadRequest, "offset 必须是整数")
			return
		}
		payload, err := s.store.AdminListMonsters(values.Get("q"), limit, offset)
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		payload["ok"] = true
		s.sendJSON(w, r, http.StatusOK, payload)
	case len(parts) == 1 && method == http.MethodPost:
		var input store.MonsterInput
		if !s.readAdminJSON(w, r, &input) {
			return
		}
		detail, err := s.store.AdminCreateMonster(input)
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "monster": detail})
	case len(parts) == 2:
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			s.sendAdminError(w, r, http.StatusBadRequest, "魔灵 ID 必须是整数")
			return
		}
		switch method {
		case http.MethodGet:
			detail, err := s.store.AdminMonsterDetail(id)
			if err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "monster": detail})
		case http.MethodPut:
			var input store.MonsterInput
			if !s.readAdminJSON(w, r, &input) {
				return
			}
			detail, err := s.store.AdminUpdateMonster(id, input)
			if err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "monster": detail})
		case http.MethodDelete:
			if err := s.store.AdminDeleteMonster(id); err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "deleted": id})
		default:
			s.adminMethodNotAllowed(w, r, method, "GET, PUT, DELETE")
		}
	case len(parts) == 3 && parts[2] == "icon":
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			s.sendAdminError(w, r, http.StatusBadRequest, "魔灵 ID 必须是整数")
			return
		}
		switch method {
		case http.MethodPut:
			var payload struct {
				ImageBase64 string `json:"image_base64"`
				Filename    string `json:"filename"`
			}
			if !s.readAdminJSON(w, r, &payload) {
				return
			}
			if strings.TrimSpace(payload.ImageBase64) == "" {
				s.sendAdminError(w, r, http.StatusBadRequest, "缺少 image_base64")
				return
			}
			raw, err := imgutil.DecodeBase64Bytes(payload.ImageBase64)
			if err != nil {
				s.sendAdminError(w, r, http.StatusBadRequest, err.Error())
				return
			}
			detail, err := s.store.AdminSetIcon(id, raw, payload.Filename)
			if err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "monster": detail})
		case http.MethodDelete:
			detail, err := s.store.AdminDeleteIcon(id)
			if err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "monster": detail})
		default:
			s.adminMethodNotAllowed(w, r, method, "PUT, DELETE")
		}
	default:
		s.sendAdminError(w, r, http.StatusNotFound, "not found")
	}
}

func (s *Server) adminNightmare(w http.ResponseWriter, r *http.Request, parts []string, method string) {
	switch {
	case len(parts) == 1 && method == http.MethodGet:
		value := r.URL.Query().Get("monster_id")
		monsterID, err := strconv.Atoi(value)
		if value == "" || err != nil {
			s.sendAdminError(w, r, http.StatusBadRequest, "monster_id 必须是整数")
			return
		}
		rows, err := s.store.AdminListNightmares(monsterID)
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		s.sendJSON(w, r, http.StatusOK, map[string]any{
			"ok": true, "monster_id": monsterID, "nightmares": rows,
		})
	case len(parts) == 1 && method == http.MethodPost:
		var input store.NightmareInput
		if !s.readAdminJSON(w, r, &input) {
			return
		}
		row, err := s.store.AdminCreateNightmare(input)
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "nightmare": row})
	case len(parts) == 2:
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			s.sendAdminError(w, r, http.StatusBadRequest, "噩梦对局 ID 必须是整数")
			return
		}
		switch method {
		case http.MethodPut:
			var input store.NightmareInput
			if !s.readAdminJSON(w, r, &input) {
				return
			}
			row, err := s.store.AdminUpdateNightmare(id, input)
			if err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "nightmare": row})
		case http.MethodDelete:
			if err := s.store.AdminDeleteNightmare(id); err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "deleted": id})
		default:
			s.adminMethodNotAllowed(w, r, method, "PUT, DELETE")
		}
	default:
		s.sendAdminError(w, r, http.StatusNotFound, "not found")
	}
}

func (s *Server) adminTags(w http.ResponseWriter, r *http.Request, parts []string, method string) {
	switch {
	case len(parts) == 1 && method == http.MethodGet:
		tags, err := s.store.AdminListTags()
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "tags": tags})
	case len(parts) == 1 && method == http.MethodPost:
		var input store.TagInput
		if !s.readAdminJSON(w, r, &input) {
			return
		}
		tag, err := s.store.AdminCreateTag(input)
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "tag": tag})
	case len(parts) == 2:
		key := parts[1]
		switch method {
		case http.MethodPut:
			var input store.TagInput
			if !s.readAdminJSON(w, r, &input) {
				return
			}
			tag, err := s.store.AdminUpdateTag(key, input)
			if err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "tag": tag})
		case http.MethodDelete:
			if err := s.store.AdminDeleteTag(key); err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "deleted": key})
		default:
			s.adminMethodNotAllowed(w, r, method, "PUT, DELETE")
		}
	default:
		s.sendAdminError(w, r, http.StatusNotFound, "not found")
	}
}

func (s *Server) adminFamilies(w http.ResponseWriter, r *http.Request, parts []string, method string) {
	switch {
	case len(parts) == 1 && method == http.MethodGet:
		families, err := s.store.AdminListFamilies()
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "families": families})
	case len(parts) == 1 && method == http.MethodPost:
		var input store.FamilyInput
		if !s.readAdminJSON(w, r, &input) {
			return
		}
		family, err := s.store.AdminCreateFamily(input)
		if err != nil {
			s.handleAdminError(w, r, err)
			return
		}
		s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "family": family})
	case len(parts) == 2:
		id, err := strconv.Atoi(parts[1])
		if err != nil {
			s.sendAdminError(w, r, http.StatusBadRequest, "家族 ID 必须是整数")
			return
		}
		switch method {
		case http.MethodPut:
			var input store.FamilyInput
			if !s.readAdminJSON(w, r, &input) {
				return
			}
			family, err := s.store.AdminUpdateFamily(id, input)
			if err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "family": family})
		case http.MethodDelete:
			if err := s.store.AdminDeleteFamily(id); err != nil {
				s.handleAdminError(w, r, err)
				return
			}
			s.sendJSON(w, r, http.StatusOK, map[string]any{"ok": true, "deleted": id})
		default:
			s.adminMethodNotAllowed(w, r, method, "PUT, DELETE")
		}
	default:
		s.sendAdminError(w, r, http.StatusNotFound, "not found")
	}
}
