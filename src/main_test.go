package main

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sherry0429/summonerswarwiki/src/internal/auth"
	"github.com/sherry0429/summonerswarwiki/src/internal/db"
	"github.com/sherry0429/summonerswarwiki/src/internal/server"
	"github.com/sherry0429/summonerswarwiki/src/internal/store"
)

type testStack struct {
	srv     *httptest.Server
	token   string
	handle  *sql.DB
	store   *store.Store
	cleanup func()
}

var (
	normalStack *testStack
	baseStack   *testStack
)

func TestMain(m *testing.M) {
	var err error
	normalStack, err = newTestStack("")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	baseStack, err = newTestStack("/swapii")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		normalStack.cleanup()
		os.Exit(1)
	}
	code := m.Run()
	normalStack.cleanup()
	baseStack.cleanup()
	os.Exit(code)
}

func newTestStack(basePath string) (*testStack, error) {
	tmpDir, err := os.MkdirTemp("", "sw-http-test-*")
	if err != nil {
		return nil, err
	}
	dbPath := filepath.Join(tmpDir, "summonerswar.db")
	if _, err := ensureSeedDatabase(embeddedFS, dbPath, true); err != nil {
		os.RemoveAll(tmpDir)
		return nil, err
	}
	handle, err := db.Open(dbPath)
	if err != nil {
		os.RemoveAll(tmpDir)
		return nil, err
	}
	version, err := db.UserVersion(handle)
	if err != nil || version != db.SchemaVersion {
		handle.Close()
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("unexpected seed schema version %d: %v", version, err)
	}
	placeholder, err := embeddedFS.ReadFile("web/placeholder.svg")
	if err != nil {
		handle.Close()
		os.RemoveAll(tmpDir)
		return nil, err
	}
	authStore := auth.New(handle)
	token, err := authStore.AdminToken()
	if err != nil {
		handle.Close()
		os.RemoveAll(tmpDir)
		return nil, err
	}
	dataStore, err := store.New(store.Options{
		DB:             handle,
		DBPath:         dbPath,
		DBExternal:     true,
		DatabaseName:   "summonerswar.db",
		PlaceholderSVG: placeholder,
		URLPrefix:      basePath,
	})
	if err != nil {
		handle.Close()
		os.RemoveAll(tmpDir)
		return nil, err
	}
	handler := server.New(server.Options{
		Store:          dataStore,
		Auth:           authStore,
		WebFS:          embeddedFS,
		WebRoot:        "web",
		PlaceholderSVG: placeholder,
		BasePath:       basePath,
	})
	srv := httptest.NewServer(handler)
	return &testStack{
		srv:    srv,
		token:  token,
		handle: handle,
		store:  dataStore,
		cleanup: func() {
			srv.Close()
			handle.Close()
			os.RemoveAll(tmpDir)
		},
	}, nil
}

func (s *testStack) assetBytes(t *testing.T, filename string) []byte {
	t.Helper()
	asset, found, err := s.store.ReadAsset(filename)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatalf("asset %s not found", filename)
	}
	return asset.Data
}

type reply struct {
	status int
	header http.Header
	body   []byte
}

func doRequest(t *testing.T, srv *httptest.Server, method, path string, body []byte,
	headers map[string]string) reply {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	client := &http.Client{
		Transport: srv.Client().Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{status: resp.StatusCode, header: resp.Header.Clone(), body: data}
}

func (s *testStack) jsonRequest(t *testing.T, method, path string, payload any, token string) (int, map[string]any) {
	t.Helper()
	var body []byte
	headers := map[string]string{}
	if token != "" {
		headers["X-Auth-Token"] = token
	}
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		headers["Content-Type"] = "application/json"
	}
	reply := doRequest(t, s.srv, method, path, body, headers)
	var data map[string]any
	if len(reply.body) > 0 {
		if err := json.Unmarshal(reply.body, &data); err != nil {
			t.Fatalf("%s %s: invalid JSON %q: %v", method, path, reply.body, err)
		}
	}
	return reply.status, data
}

func jsonMap(t *testing.T, value any, label string) map[string]any {
	t.Helper()
	out, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s: expected object, got %T", label, value)
	}
	return out
}

func jsonSlice(t *testing.T, value any, label string) []any {
	t.Helper()
	out, ok := value.([]any)
	if !ok {
		t.Fatalf("%s: expected array, got %T", label, value)
	}
	return out
}

func jsonInt(t *testing.T, value any, label string) int {
	t.Helper()
	number, ok := value.(float64)
	if !ok {
		t.Fatalf("%s: expected number, got %T", label, value)
	}
	return int(number)
}

func TestStatusAndAuth(t *testing.T) {
	status, data := normalStack.jsonRequest(t, "GET", "/api/status", nil, normalStack.token)
	if status != 200 || data["ok"] != true {
		t.Fatalf("status failed: %d %v", status, data)
	}
	if jsonInt(t, data["monsters"], "monsters") < 1200 ||
		jsonInt(t, data["icons"], "icons") < 1200 ||
		jsonInt(t, data["stats"], "stats") < 900 ||
		jsonInt(t, data["tagged"], "tagged") < 1000 {
		t.Fatalf("unexpected status counts: %v", data)
	}
	if data["database"] != "summonerswar.db" {
		t.Fatalf("database=%v", data["database"])
	}

	for _, token := range []string{"", "invalid-token"} {
		status, data = normalStack.jsonRequest(t, "GET", "/api/status", nil, token)
		if status != 401 || data["matched"] != false {
			t.Fatalf("token %q: expected 401, got %d %v", token, status, data)
		}
	}
	reply := doRequest(t, normalStack.srv, "GET", "/api/status", nil,
		map[string]string{"Authorization": "Bearer " + normalStack.token})
	if reply.status != 200 {
		t.Fatalf("Bearer auth failed: %d", reply.status)
	}
	if reply.header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("missing CORS header")
	}
}

func TestMonsterListAndSearch(t *testing.T) {
	status, data := normalStack.jsonRequest(t, "GET", "/api/monsters?limit=3", nil, normalStack.token)
	if status != 200 || data["ok"] != true {
		t.Fatalf("list failed")
	}
	if jsonInt(t, data["total"], "total") < 1200 {
		t.Fatalf("unexpected total")
	}
	monsters := jsonSlice(t, data["monsters"], "monsters")
	if len(monsters) != 3 {
		t.Fatalf("len=%d", len(monsters))
	}
	sample := jsonMap(t, monsters[0], "monster")
	if sample["natural_stars"] == nil || jsonInt(t, sample["base_hp"], "base_hp") <= 0 ||
		jsonInt(t, sample["base_attack"], "base_attack") <= 0 ||
		jsonInt(t, sample["base_defense"], "base_defense") <= 0 ||
		jsonInt(t, sample["base_speed"], "base_speed") <= 0 {
		t.Fatalf("missing base stats: %v", sample)
	}
	if !strings.HasPrefix(sample["image_url"].(string), "/images/") {
		t.Fatalf("image_url=%v", sample["image_url"])
	}

	_, data = normalStack.jsonRequest(t, "GET", "/api/monsters?element=water&stars=5&limit=5", nil, normalStack.token)
	for _, item := range jsonSlice(t, data["monsters"], "monsters") {
		monster := jsonMap(t, item, "monster")
		if monster["element"] != "Water" || jsonInt(t, monster["natural_stars"], "stars") != 5 {
			t.Fatalf("filter mismatch: %v", monster)
		}
	}

	status, data = normalStack.jsonRequest(t, "GET", "/api/monsters?sort=hp&order=desc&limit=10&offset=0", nil, normalStack.token)
	if status != 200 || data["sort"] != "hp" || data["order"] != "desc" {
		t.Fatalf("sort metadata wrong")
	}
	page1 := jsonSlice(t, data["monsters"], "monsters")
	last := -1
	for i, item := range page1 {
		hp := jsonInt(t, jsonMap(t, item, "monster")["base_hp"], "base_hp")
		if i > 0 && hp > last {
			t.Fatalf("hp not descending")
		}
		last = hp
	}
	_, page2 := normalStack.jsonRequest(t, "GET", "/api/monsters?sort=hp&order=desc&limit=10&offset=10", nil, normalStack.token)
	if jsonMap(t, page1[0], "monster")["monster_id"] ==
		jsonMap(t, jsonSlice(t, page2["monsters"], "monsters")[0], "monster")["monster_id"] {
		t.Fatalf("pagination returned same row")
	}
	_, asc := normalStack.jsonRequest(t, "GET", "/api/monsters?sort=hp&order=asc&limit=3&offset=0", nil, normalStack.token)
	ascItems := jsonSlice(t, asc["monsters"], "monsters")
	for i := 1; i < len(ascItems); i++ {
		prev := jsonInt(t, jsonMap(t, ascItems[i-1], "monster")["base_hp"], "base_hp")
		cur := jsonInt(t, jsonMap(t, ascItems[i], "monster")["base_hp"], "base_hp")
		if cur < prev {
			t.Fatalf("hp not ascending")
		}
	}

	_, tagData := normalStack.jsonRequest(t, "GET", "/api/monsters?tag=aoe_immunity&limit=10", nil, normalStack.token)
	for _, item := range jsonSlice(t, tagData["monsters"], "monsters") {
		found := false
		for _, tagItem := range jsonSlice(t, jsonMap(t, item, "monster")["tags"], "tags") {
			if jsonMap(t, tagItem, "tag")["key"] == "aoe_immunity" {
				found = true
			}
		}
		if !found {
			t.Fatalf("tag filter not respected")
		}
	}
	_, cnTag := normalStack.jsonRequest(t, "GET", "/api/monsters?tag="+url.QueryEscape("群体免疫")+"&limit=10", nil, normalStack.token)
	if jsonInt(t, cnTag["total"], "total") == 0 {
		t.Fatalf("Chinese tag label matched nothing")
	}
	_, qData := normalStack.jsonRequest(t, "GET", "/api/monsters?q="+url.QueryEscape("群体免疫")+"&limit=10", nil, normalStack.token)
	if jsonInt(t, qData["total"], "total") == 0 {
		t.Fatalf("tag text query matched nothing")
	}

	_, data = normalStack.jsonRequest(t, "GET", "/api/search?name=Bastet", nil, normalStack.token)
	if data["matched"] != true || data["match_type"] != "name" {
		t.Fatalf("name search failed")
	}
	monster := jsonMap(t, jsonMap(t, data["monster"], "monster"), "monster")
	if monster["name"] != "Bastet" || monster["pick_rate"] == nil ||
		jsonInt(t, monster["base_hp"], "base_hp") <= 0 ||
		len(jsonSlice(t, monster["tags"], "tags")) == 0 {
		t.Fatalf("name record incomplete: %v", monster)
	}
	if !strings.HasPrefix(jsonMap(t, monster["image"], "image")["url"].(string), "/images/") {
		t.Fatalf("image URL missing")
	}

	_, data = normalStack.jsonRequest(t, "GET", "/api/search?name=Desert%20Queen", nil, normalStack.token)
	if data["matched"] != true || len(jsonSlice(t, data["monsters"], "monsters")) < 5 {
		t.Fatalf("family search failed")
	}
	_, data = normalStack.jsonRequest(t, "GET", "/api/search?name=ThisMonsterDoesNotExist12345", nil, normalStack.token)
	if data["matched"] != false || len(jsonSlice(t, data["monsters"], "monsters")) != 0 {
		t.Fatalf("no-match search should be empty")
	}

	_, data = normalStack.jsonRequest(t, "GET", "/api/search?monster_id=20511", nil, normalStack.token)
	monster = jsonMap(t, data["monster"], "monster")
	picks := jsonSlice(t, monster["nightmare_picks"], "picks")
	if data["matched"] != true || len(picks) != 3 {
		t.Fatalf("id search picks=%d", len(picks))
	}
	if jsonInt(t, monster["nightmare_total"], "total") <= 3 ||
		jsonInt(t, monster["nightmare_returned"], "returned") != 3 {
		t.Fatalf("nightmare counters wrong")
	}
	firstPick := jsonMap(t, picks[0], "pick")
	opponent := jsonMap(t, firstPick["opponent1"], "opponent1")
	if opponent["name"] == nil || !strings.HasPrefix(opponent["image_url"].(string), "/images/") {
		t.Fatalf("opponent incomplete")
	}
	_, data = normalStack.jsonRequest(t, "GET", "/api/search?monster_id=20511&embed_images=none&nightmare_limit=0", nil, normalStack.token)
	if got := len(jsonSlice(t, jsonMap(t, data["monster"], "monster")["nightmare_picks"], "picks")); got != 20 {
		t.Fatalf("nightmare_limit=0 returned %d", got)
	}

	// Image search via JSON base64.
	icon := normalStack.assetBytes(t, "20505.png")
	status, data = normalStack.jsonRequest(t, "POST", "/api/search", map[string]any{
		"image_base64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(icon),
		"embed_images": "none",
	}, normalStack.token)
	if status != 200 || data["matched"] != true || data["match_type"] != "image" || data["verified"] != true {
		t.Fatalf("image search failed: %d %v", status, data["error"])
	}
	// 20505.png is the awakened dark Desert Queen avatar, so the awakened
	// profile (Nephthys) is the canonical match.
	if jsonInt(t, jsonMap(t, jsonSlice(t, data["monsters"], "monsters")[0], "monster")["monster_id"], "id") != 20515 {
		t.Fatalf("image search top id wrong")
	}
	if confidence, ok := data["confidence"].(float64); !ok || confidence < 90 {
		t.Fatalf("confidence=%v", data["confidence"])
	}
	if len(jsonSlice(t, data["candidates"], "candidates")) <= 1 {
		t.Fatalf("expected candidates")
	}
	if jsonMap(t, jsonMap(t, jsonSlice(t, data["monsters"], "monsters")[0], "monster")["image"], "image")["base64"] != nil {
		t.Fatalf("embed none should not include base64")
	}
	if data["nightmare_picks"] == nil || data["nightmare_limit"] != float64(3) {
		t.Fatalf("image top-level nightmare fields missing")
	}

	// Raw image upload.
	reply := doRequest(t, normalStack.srv, "POST", "/api/search", icon,
		map[string]string{"Content-Type": "image/png", "X-Auth-Token": normalStack.token})
	var rawData map[string]any
	if err := json.Unmarshal(reply.body, &rawData); err != nil {
		t.Fatal(err)
	}
	if reply.status != 200 || rawData["matched"] != true ||
		jsonInt(t, jsonMap(t, jsonSlice(t, rawData["monsters"], "monsters")[0], "monster")["monster_id"], "id") != 20515 {
		t.Fatalf("raw image upload failed")
	}

	// Form search.
	form := doRequest(t, normalStack.srv, "POST", "/api/search",
		[]byte("name=Bastet"), map[string]string{
			"Content-Type": "application/x-www-form-urlencoded",
			"X-Auth-Token": normalStack.token,
		})
	if form.status != 200 || !bytes.Contains(form.body, []byte(`"matched":true`)) {
		t.Fatalf("form search failed: %s", form.body)
	}

	// Non-monster image.
	rng := rand.New(rand.NewSource(7))
	noise := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			noise.SetRGBA(x, y, color.RGBA{
				R: uint8(rng.Intn(256)), G: uint8(rng.Intn(256)),
				B: uint8(rng.Intn(256)), A: 255,
			})
		}
	}
	var noiseBuf bytes.Buffer
	if err := png.Encode(&noiseBuf, noise); err != nil {
		t.Fatal(err)
	}
	_, data = normalStack.jsonRequest(t, "POST", "/api/search", map[string]any{
		"image_base64": base64.StdEncoding.EncodeToString(noiseBuf.Bytes()),
		"embed_images": "none",
	}, normalStack.token)
	if data["matched"] != false || data["verified"] != false {
		t.Fatalf("noise should not match")
	}
	foundStructNote := false
	for _, note := range jsonSlice(t, data["notes"], "notes") {
		if strings.Contains(note.(string), "结构校验") {
			foundStructNote = true
		}
	}
	if !foundStructNote {
		t.Fatalf("structural note missing")
	}

	// Duplicate icon group.
	dup := normalStack.assetBytes(t, "1000102.png")
	_, data = normalStack.jsonRequest(t, "POST", "/api/search", map[string]any{
		"image_base64": base64.StdEncoding.EncodeToString(dup),
		"embed_images": "none",
	}, normalStack.token)
	foundDup := false
	for _, item := range jsonSlice(t, data["candidates"], "candidates") {
		if jsonInt(t, jsonMap(t, item, "candidate")["monster_id"], "id") == 1000112 {
			foundDup = true
		}
	}
	if !foundDup {
		t.Fatalf("duplicate group missing")
	}

	// Default embed mode.
	_, data = normalStack.jsonRequest(t, "GET", "/api/search?monster_id=20511", nil, normalStack.token)
	monster = jsonMap(t, data["monster"], "monster")
	if !strings.HasPrefix(jsonMap(t, monster["image"], "image")["base64"].(string), "data:image/png;base64,") {
		t.Fatalf("default embed missing primary base64")
	}
	if !strings.HasPrefix(data["image_base64"].(string), "data:image/png;base64,") {
		t.Fatalf("top-level base64 missing")
	}
	picks = jsonSlice(t, monster["nightmare_picks"], "picks")
	opponent = jsonMap(t, jsonMap(t, picks[0], "pick")["opponent1"], "opponent1")
	if opponent["image_base64"] == nil || jsonMap(t, opponent["image"], "image")["base64"] == nil {
		t.Fatalf("opponent base64 missing in default embed")
	}
	_, data = normalStack.jsonRequest(t, "GET", "/api/search?monster_id=20511&embed_images=primary", nil, normalStack.token)
	monster = jsonMap(t, data["monster"], "monster")
	if jsonMap(t, monster["image"], "image")["base64"] == nil {
		t.Fatalf("primary embed missing")
	}
	if jsonMap(t, jsonMap(t, jsonSlice(t, monster["nightmare_picks"], "picks")[0], "pick")["opponent1"], "opponent1")["image_base64"] != nil {
		t.Fatalf("primary embed should not embed opponents")
	}

	// Errors.
	status, data = normalStack.jsonRequest(t, "POST", "/api/search", map[string]any{
		"image_base64": "!!!not-base64!!!",
	}, normalStack.token)
	if status != 400 || data["matched"] != false || data["error"] == nil {
		t.Fatalf("invalid base64 should be 400")
	}
	status, data = normalStack.jsonRequest(t, "POST", "/api/search", map[string]any{}, normalStack.token)
	if status != 400 || data["matched"] != false {
		t.Fatalf("empty JSON body should be 400")
	}
}

func TestStaticAssetsAndHTML(t *testing.T) {
	root := doRequest(t, normalStack.srv, "GET", "/", nil, nil)
	if root.status != 200 {
		t.Fatalf("root status=%d", root.status)
	}
	html := string(root.body)
	if !strings.Contains(html, `href="static/style.css"`) ||
		!strings.Contains(html, `src="static/app.js"`) ||
		!strings.Contains(html, `href="list"`) ||
		!strings.Contains(html, `href="admin"`) ||
		!strings.Contains(html, `name="sw-token"`) ||
		strings.Contains(html, "__ADMIN_TOKEN__") {
		t.Fatalf("index HTML wrong")
	}
	if !strings.Contains(html, `content="`+normalStack.token+`"`) {
		t.Fatalf("admin token was not injected")
	}

	list := doRequest(t, normalStack.srv, "GET", "/list", nil, nil)
	if list.status != 200 {
		t.Fatalf("list status=%d", list.status)
	}
	listHTML := string(list.body)
	if !strings.Contains(listHTML, `href="static/list.css"`) ||
		!strings.Contains(listHTML, `src="static/list.js"`) ||
		!strings.Contains(listHTML, `href="./"`) ||
		!strings.Contains(listHTML, `href="admin"`) ||
		strings.Contains(listHTML, "__ADMIN_TOKEN__") {
		t.Fatalf("list HTML wrong")
	}
	if !strings.Contains(string(doRequest(t, normalStack.srv, "GET", "/list.html", nil, nil).body), `src="static/list.js"`) {
		t.Fatalf("/list.html aliases /list")
	}

	adminPage := doRequest(t, normalStack.srv, "GET", "/admin", nil, nil)
	if adminPage.status != 200 {
		t.Fatalf("admin page status=%d", adminPage.status)
	}
	adminHTML := string(adminPage.body)
	if !strings.Contains(adminHTML, `href="static/admin.css"`) ||
		!strings.Contains(adminHTML, `src="static/admin.js"`) ||
		!strings.Contains(adminHTML, `name="sw-token"`) ||
		!strings.Contains(adminHTML, `content="`+normalStack.token+`"`) ||
		strings.Contains(adminHTML, "__ADMIN_TOKEN__") {
		t.Fatalf("admin HTML wrong")
	}
	if got := doRequest(t, normalStack.srv, "GET", "/admin.html", nil, nil); got.status != 200 ||
		!strings.Contains(string(got.body), `src="static/admin.js"`) {
		t.Fatalf("/admin.html alias failed: %d", got.status)
	}
	adminRedirect := doRequest(t, normalStack.srv, "GET", "/admin/", nil, nil)
	if adminRedirect.status != 301 || adminRedirect.header.Get("Location") != "/admin" {
		t.Fatalf("admin redirect wrong: %d %q", adminRedirect.status, adminRedirect.header.Get("Location"))
	}
	adminJS := doRequest(t, normalStack.srv, "GET", "/static/admin.js", nil, nil)
	adminCSS := doRequest(t, normalStack.srv, "GET", "/static/admin.css", nil, nil)
	if adminJS.status != 200 || !bytes.Contains(adminJS.body, []byte("api/admin/lookups")) ||
		adminCSS.status != 200 || !bytes.Contains(adminCSS.body, []byte(".admin-grid")) {
		t.Fatalf("admin assets not served correctly")
	}

	css := doRequest(t, normalStack.srv, "GET", "/static/style.css", nil, nil)
	if css.status != 200 || !bytes.Contains(css.body, []byte("--gold")) {
		t.Fatalf("style.css wrong: %d", css.status)
	}
	if !bytes.Contains(doRequest(t, normalStack.srv, "GET", "/static/list.js", nil, nil).body, []byte("api/monsters")) {
		t.Fatalf("list.js wrong")
	}
	if css.header.Get("Access-Control-Allow-Origin") != "*" || css.header.Get("ETag") == "" {
		t.Fatalf("static CORS/ETag missing")
	}
	notModified := doRequest(t, normalStack.srv, "GET", "/static/style.css", nil,
		map[string]string{"If-None-Match": css.header.Get("ETag")})
	if notModified.status != 304 {
		t.Fatalf("ETag conditional response=%d", notModified.status)
	}
	svg := doRequest(t, normalStack.srv, "GET", "/static/placeholder.svg", nil, nil)
	if svg.status != 200 || !bytes.Contains(svg.body, []byte("<svg")) {
		t.Fatalf("placeholder.svg wrong")
	}
	icon := doRequest(t, normalStack.srv, "GET", "/images/20511.png", nil, nil)
	if icon.status != 200 || icon.header.Get("Content-Type") != "image/png" || len(icon.body) < 1000 {
		t.Fatalf("image serving wrong: %d %s %d", icon.status, icon.header.Get("Content-Type"), len(icon.body))
	}
	missing := doRequest(t, normalStack.srv, "GET", "/images/99999999.png", nil, nil)
	if missing.status != 200 || missing.header.Get("X-Placeholder") != "1" ||
		!bytes.Contains(missing.body, []byte("<svg")) {
		t.Fatalf("missing image placeholder wrong")
	}
	favicon := doRequest(t, normalStack.srv, "GET", "/favicon.ico", nil, nil)
	if favicon.status != 200 || !strings.Contains(favicon.header.Get("Content-Type"), "svg") {
		t.Fatalf("favicon wrong")
	}
	notFound := doRequest(t, normalStack.srv, "GET", "/nope", nil, nil)
	var notFoundData map[string]any
	if err := json.Unmarshal(notFound.body, &notFoundData); err != nil {
		t.Fatal(err)
	}
	if notFound.status != 404 || notFoundData["matched"] != false {
		t.Fatalf("404 response wrong")
	}

	// HEAD must return headers without a body.
	head := doRequest(t, normalStack.srv, "HEAD", "/api/status", nil,
		map[string]string{"X-Auth-Token": normalStack.token})
	if head.status != 200 || len(head.body) != 0 {
		t.Fatalf("HEAD response wrong: %d len=%d", head.status, len(head.body))
	}

	// OPTIONS is global and unauthenticated.
	options := doRequest(t, normalStack.srv, "OPTIONS", "/api/status", nil, nil)
	if options.status != 204 || !strings.Contains(options.header.Get("Access-Control-Allow-Methods"), "GET") {
		t.Fatalf("OPTIONS response wrong")
	}

	// Gzip compression for a large asset.
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	req, err := http.NewRequest("GET", normalStack.srv.URL+"/static/style.css", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("static asset was not gzipped")
	}
	reader, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(unzipped, []byte("--gold")) {
		t.Fatalf("gzip body wrong")
	}

	// Large JSON responses are gzipped as well.
	req, err = http.NewRequest("GET", normalStack.srv.URL+"/api/search?monster_id=20511", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("X-Auth-Token", normalStack.token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("large JSON was not gzipped")
	}
}

func TestBasePathRoutes(t *testing.T) {
	for _, path := range []string{"/swapii/api/status", "/api/status"} {
		status, data := baseStack.jsonRequest(t, "GET", path, nil, baseStack.token)
		if status != 200 || data["ok"] != true || data["url_prefix"] != "/swapii" {
			t.Fatalf("%s failed: %d %v", path, status, data)
		}
	}
	_, data := baseStack.jsonRequest(t, "GET", "/swapii/api/search?monster_id=20511&embed_images=none", nil, baseStack.token)
	monster := jsonMap(t, data["monster"], "monster")
	if monster["image_url"] != "/swapii/images/20511.png" ||
		jsonMap(t, monster["image"], "image")["url"] != "/swapii/images/20511.png" {
		t.Fatalf("prefixed image URL missing: %v", monster["image_url"])
	}
	image := doRequest(t, baseStack.srv, "GET", "/swapii/images/20511.png", nil, nil)
	if image.status != 200 || image.header.Get("Content-Type") != "image/png" {
		t.Fatalf("prefixed image failed")
	}
	css := doRequest(t, baseStack.srv, "GET", "/swapii/static/style.css", nil, nil)
	if css.status != 200 || !bytes.Contains(css.body, []byte("--gold")) {
		t.Fatalf("prefixed static failed")
	}
	root := doRequest(t, baseStack.srv, "GET", "/swapii/", nil, nil)
	if root.status != 200 || !strings.Contains(string(root.body), `href="static/style.css"`) ||
		!strings.Contains(string(root.body), `src="static/app.js"`) ||
		!strings.Contains(string(root.body), `href="list"`) {
		t.Fatalf("prefixed root HTML wrong")
	}
	list := doRequest(t, baseStack.srv, "GET", "/swapii/list", nil, nil)
	if list.status != 200 || !strings.Contains(string(list.body), `href="static/list.css"`) ||
		!strings.Contains(string(list.body), `src="static/list.js"`) ||
		!strings.Contains(string(list.body), `href="./"`) {
		t.Fatalf("prefixed list HTML wrong")
	}
	adminPage := doRequest(t, baseStack.srv, "GET", "/swapii/admin", nil, nil)
	if adminPage.status != 200 ||
		!strings.Contains(string(adminPage.body), `href="static/admin.css"`) ||
		!strings.Contains(string(adminPage.body), `src="static/admin.js"`) {
		t.Fatalf("prefixed admin HTML wrong")
	}
	adminRedirect := doRequest(t, baseStack.srv, "GET", "/swapii/admin/", nil, nil)
	if adminRedirect.status != 301 || adminRedirect.header.Get("Location") != "/swapii/admin" {
		t.Fatalf("prefixed admin redirect wrong: %d %q", adminRedirect.status, adminRedirect.header.Get("Location"))
	}
	adminJS := doRequest(t, baseStack.srv, "GET", "/swapii/static/admin.js", nil, nil)
	if adminJS.status != 200 || !bytes.Contains(adminJS.body, []byte("api/admin/lookups")) {
		t.Fatalf("prefixed admin.js wrong")
	}
	_, data = baseStack.jsonRequest(t, "GET", "/swapii/api/monsters?sort=speed&order=desc&limit=10", nil, baseStack.token)
	if data["ok"] != true || data["sort"] != "speed" || data["order"] != "desc" {
		t.Fatalf("prefixed list API wrong")
	}
	_, data = baseStack.jsonRequest(t, "GET", "/swapii/api/monsters?tag=aoe_immunity&limit=5", nil, baseStack.token)
	if jsonInt(t, data["total"], "total") == 0 {
		t.Fatalf("prefixed tag filter empty")
	}
	_, data = baseStack.jsonRequest(t, "GET", "/swapii/api/admin/lookups", nil, baseStack.token)
	if data["ok"] != true {
		t.Fatalf("prefixed admin lookups failed")
	}
	_, data = baseStack.jsonRequest(t, "GET", "/swapii/api/admin/monsters/20511", nil, baseStack.token)
	adminMonster := jsonMap(t, data["monster"], "admin monster")
	if jsonMap(t, adminMonster["icon"], "icon")["url"] != "/swapii/images/20511.png" {
		t.Fatalf("prefixed admin icon URL wrong: %v", adminMonster["icon"])
	}

	redirect := doRequest(t, baseStack.srv, "GET", "/swapii/list/", nil, nil)
	if redirect.status != 301 || redirect.header.Get("Location") != "/swapii/list" {
		t.Fatalf("list redirect wrong: %d %q", redirect.status, redirect.header.Get("Location"))
	}
	redirect = doRequest(t, baseStack.srv, "GET", "/swapii", nil, nil)
	if redirect.status != 301 || redirect.header.Get("Location") != "/swapii/" {
		t.Fatalf("prefix redirect wrong: %d %q", redirect.status, redirect.header.Get("Location"))
	}
	redirect = doRequest(t, baseStack.srv, "GET", "/swapii?x=1", nil, nil)
	if redirect.status != 301 || redirect.header.Get("Location") != "/swapii/?x=1" {
		t.Fatalf("prefix redirect with query wrong: %d %q", redirect.status, redirect.header.Get("Location"))
	}
	notFound := doRequest(t, baseStack.srv, "GET", "/swapii/nope", nil, nil)
	var notFoundData map[string]any
	if err := json.Unmarshal(notFound.body, &notFoundData); err != nil {
		t.Fatal(err)
	}
	if notFound.status != 404 || notFoundData["matched"] != false {
		t.Fatalf("prefixed 404 wrong")
	}
}

func TestReloadEndpoint(t *testing.T) {
	status, data := normalStack.jsonRequest(t, "POST", "/api/reload", nil, normalStack.token)
	if status != 200 || data["ok"] != true || jsonInt(t, data["monsters"], "monsters") < 1200 {
		t.Fatalf("reload failed: %d %v", status, data)
	}
}

func TestConcurrentRequests(t *testing.T) {
	icon := normalStack.assetBytes(t, "20505.png")
	imageBody, err := json.Marshal(map[string]any{
		"image_base64": base64.StdEncoding.EncodeToString(icon),
		"embed_images": "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{
		"/api/status",
		"/api/search?monster_id=20511&embed_images=none",
		"/api/monsters?sort=hp&order=desc&limit=5",
		"/api/search?name=Bastet&embed_images=none",
	}
	client := &http.Client{Transport: normalStack.srv.Client().Transport}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 8; i++ {
		path := paths[i%len(paths)]
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			req, err := http.NewRequest("GET", normalStack.srv.URL+path, nil)
			if err != nil {
				errs <- err
				return
			}
			req.Header.Set("X-Auth-Token", normalStack.token)
			resp, err := client.Do(req)
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				errs <- err
				return
			}
			if resp.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("%s: status %d: %s", path, resp.StatusCode, body)
			}
		}(path)
	}
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequest("POST", normalStack.srv.URL+"/api/search",
				bytes.NewReader(imageBody))
			if err != nil {
				errs <- err
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Auth-Token", normalStack.token)
			resp, err := client.Do(req)
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				errs <- err
				return
			}
			var data map[string]any
			if err := json.Unmarshal(body, &data); err != nil {
				errs <- err
				return
			}
			if resp.StatusCode != http.StatusOK || data["matched"] != true {
				errs <- fmt.Errorf("image search: status %d matched %v", resp.StatusCode, data["matched"])
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestEnsureSeedDatabase(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "nested", "summonerswar.db")
	initialized, err := ensureSeedDatabase(embeddedFS, dbPath, false)
	if err != nil || !initialized {
		t.Fatalf("initial seed failed: initialized=%v err=%v", initialized, err)
	}
	if info, err := os.Stat(dbPath); err != nil || info.Size() < 1_000_000 {
		t.Fatalf("seeded database missing or too small: %v", err)
	}
	initialized, err = ensureSeedDatabase(embeddedFS, dbPath, false)
	if err != nil || initialized {
		t.Fatalf("existing database should not be overwritten: initialized=%v err=%v", initialized, err)
	}
	if err := os.WriteFile(dbPath, []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	initialized, err = ensureSeedDatabase(embeddedFS, dbPath, true)
	if err != nil || !initialized {
		t.Fatalf("reset seed failed: initialized=%v err=%v", initialized, err)
	}
	handle, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	version, err := db.UserVersion(handle)
	if err != nil || version != db.SchemaVersion {
		t.Fatalf("reset database version=%d err=%v", version, err)
	}
}

func TestAdminCRUD(t *testing.T) {
	stack, err := newTestStack("")
	if err != nil {
		t.Fatal(err)
	}
	defer stack.cleanup()
	var foreignKeys int
	if err := stack.handle.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
		t.Fatalf("foreign_keys pragma = %d, err=%v", foreignKeys, err)
	}

	// Admin APIs require the same token as the rest of /api/*.
	status, _ := stack.jsonRequest(t, "GET", "/api/admin/lookups", nil, "")
	if status != 401 {
		t.Fatalf("unauthenticated admin lookup status=%d", status)
	}
	status, lookups := stack.jsonRequest(t, "GET", "/api/admin/lookups", nil, stack.token)
	if status != 200 || lookups["ok"] != true {
		t.Fatalf("admin lookup failed: %d", status)
	}
	if elements := jsonSlice(t, lookups["elements"], "elements"); len(elements) != 5 {
		t.Fatalf("expected 5 elements, got %d", len(elements))
	}

	// Tag lifecycle.  Create the tag before assigning it to the test monster.
	status, tagResp := stack.jsonRequest(t, "POST", "/api/admin/tags", map[string]any{
		"key": "test_tag", "label": "测试标签", "category": "test",
		"description": "admin CRUD test", "sort_order": 99,
	}, stack.token)
	if status != 200 || tagResp["tag"].(map[string]any)["key"] != "test_tag" {
		t.Fatalf("create tag failed: %d %v", status, tagResp)
	}
	_, tagsList := stack.jsonRequest(t, "GET", "/api/admin/tags", nil, stack.token)
	foundTagInList := false
	for _, item := range jsonSlice(t, tagsList["tags"], "tags") {
		if jsonMap(t, item, "tag")["key"] == "test_tag" {
			foundTagInList = true
		}
	}
	if !foundTagInList {
		t.Fatalf("new tag missing from admin tag list")
	}

	createPayload := map[string]any{
		"id":            990001,
		"name":          "Admin Test Monster",
		"element":       "water",
		"family_name":   "Admin Test Family",
		"natural_stars": 5,
		"base_hp":       12345,
		"base_attack":   678,
		"base_defense":  901,
		"base_speed":    111,
		"crit_rate":     15,
		"leader_skill":  map[string]any{"attribute": "HP", "amount": 30, "area": "General"},
		"tags":          []any{"aoe_immunity", "test_tag"},
		"community_summaries": []any{
			map[string]any{"top_rune_set": "Violent + Will", "total_builds_analyzed": 42, "is_primary": true},
		},
		"stats": map[string]any{
			"pick_count": 100, "win_count": 60, "ban_count": 10, "lead_count": 20,
			"pick_rate": 1.25, "win_rate": 60.0, "ban_rate": 0.5, "lead_rate": 2.0,
		},
	}
	status, created := stack.jsonRequest(t, "POST", "/api/admin/monsters", createPayload, stack.token)
	if status != 200 || created["ok"] != true {
		t.Fatalf("create monster failed: %d %v", status, created)
	}
	monster := jsonMap(t, created["monster"], "monster")
	if jsonInt(t, monster["id"], "id") != 990001 ||
		monster["name"] != "Admin Test Monster" ||
		monster["element"] != "water" ||
		jsonInt(t, monster["natural_stars"], "stars") != 5 ||
		jsonInt(t, monster["base_hp"], "hp") != 12345 {
		t.Fatalf("created monster fields wrong: %v", monster)
	}
	if monster["family_name"] != "Admin Test Family" || monster["icon"] != nil {
		t.Fatalf("family/icon wrong after create: %v", monster)
	}
	if tags := jsonSlice(t, monster["tags"], "tags"); len(tags) != 2 {
		t.Fatalf("created tags wrong: %v", tags)
	}
	stats := jsonMap(t, monster["stats"], "stats")
	if jsonInt(t, stats["pick_count"], "pick_count") != 100 {
		t.Fatalf("created stats wrong: %v", stats)
	}
	if summaries := jsonSlice(t, monster["community_summaries"], "summaries"); len(summaries) != 1 {
		t.Fatalf("created summaries wrong: %v", summaries)
	}
	familyID := jsonInt(t, monster["family_id"], "family_id")

	// Public API must see the new monster immediately.
	status, public := stack.jsonRequest(t, "GET", "/api/search?monster_id=990001&embed_images=none", nil, stack.token)
	if status != 200 || public["matched"] != true ||
		jsonMap(t, public["monster"], "public monster")["name"] != "Admin Test Monster" {
		t.Fatalf("public search does not see new monster")
	}
	_, list := stack.jsonRequest(t, "GET", "/api/monsters?q=Admin%20Test&limit=10", nil, stack.token)
	if jsonInt(t, list["total"], "total") != 1 {
		t.Fatalf("admin-created monster missing from list: %v", list["total"])
	}
	_, adminList := stack.jsonRequest(t, "GET", "/api/admin/monsters?q=990001", nil, stack.token)
	if jsonInt(t, adminList["total"], "total") != 1 {
		t.Fatalf("admin monster list search wrong: %v", adminList["total"])
	}

	// Update tag label; public responses and lookups should reflect it.
	status, tagResp = stack.jsonRequest(t, "PUT", "/api/admin/tags/test_tag", map[string]any{
		"label": "测试标签改", "category": "test", "description": "updated", "sort_order": 100,
	}, stack.token)
	if status != 200 || tagResp["tag"].(map[string]any)["label"] != "测试标签改" {
		t.Fatalf("update tag failed: %d %v", status, tagResp)
	}
	_, public = stack.jsonRequest(t, "GET", "/api/search?monster_id=990001&embed_images=none", nil, stack.token)
	foundUpdatedTag := false
	for _, item := range jsonSlice(t, jsonMap(t, public["monster"], "monster")["tags"], "tags") {
		if jsonMap(t, item, "tag")["key"] == "test_tag" &&
			jsonMap(t, item, "tag")["label"] == "测试标签改" {
			foundUpdatedTag = true
		}
	}
	if !foundUpdatedTag {
		t.Fatalf("tag label update not reflected in public monster")
	}

	// Deleting a tag must remove it from monster records.
	status, _ = stack.jsonRequest(t, "DELETE", "/api/admin/tags/test_tag", nil, stack.token)
	if status != 200 {
		t.Fatalf("delete tag failed: %d", status)
	}
	_, public = stack.jsonRequest(t, "GET", "/api/search?monster_id=990001&embed_images=none", nil, stack.token)
	for _, item := range jsonSlice(t, jsonMap(t, public["monster"], "monster")["tags"], "tags") {
		if jsonMap(t, item, "tag")["key"] == "test_tag" {
			t.Fatalf("deleted tag still present on monster")
		}
	}

	// Family CRUD and the family rename reflected through the public API.
	status, familyResp := stack.jsonRequest(t, "POST", "/api/admin/families", map[string]any{
		"name": "Admin Test Family CRUD", "external_id": 99999, "notes": "note",
	}, stack.token)
	if status != 200 {
		t.Fatalf("create family failed: %d", status)
	}
	familyCRUDID := jsonInt(t, familyResp["family"].(map[string]any)["id"], "family id")
	_, familiesList := stack.jsonRequest(t, "GET", "/api/admin/families", nil, stack.token)
	foundFamilyInList := false
	for _, item := range jsonSlice(t, familiesList["families"], "families") {
		if jsonInt(t, jsonMap(t, item, "family")["id"], "family id") == familyCRUDID {
			foundFamilyInList = true
		}
	}
	if !foundFamilyInList {
		t.Fatalf("new family missing from admin family list")
	}
	status, familyResp = stack.jsonRequest(t, "PUT",
		"/api/admin/families/"+fmt.Sprint(familyCRUDID), map[string]any{
			"name": "Admin Test Family CRUD 2", "external_id": 99998, "notes": "note2",
		}, stack.token)
	if status != 200 || familyResp["family"].(map[string]any)["name"] != "Admin Test Family CRUD 2" {
		t.Fatalf("update family failed: %d %v", status, familyResp)
	}
	status, _ = stack.jsonRequest(t, "DELETE", "/api/admin/families/"+fmt.Sprint(familyCRUDID), nil, stack.token)
	if status != 200 {
		t.Fatalf("delete family failed: %d", status)
	}

	status, familyResp = stack.jsonRequest(t, "PUT",
		"/api/admin/families/"+fmt.Sprint(familyID), map[string]any{
			"name": "Admin Test Family Renamed", "notes": "renamed via admin",
		}, stack.token)
	if status != 200 {
		t.Fatalf("rename family failed: %d", status)
	}
	_, public = stack.jsonRequest(t, "GET", "/api/search?monster_id=990001&embed_images=none", nil, stack.token)
	if jsonMap(t, public["monster"], "monster")["family_name"] != "Admin Test Family Renamed" {
		t.Fatalf("family rename not reflected in public monster")
	}

	// Update the monster (full replacement, clearing stats/summaries).
	updatePayload := map[string]any{
		"name":                "Admin Test Monster Updated",
		"element":             "fire",
		"family_id":           familyID,
		"natural_stars":       4,
		"base_hp":             22222,
		"base_attack":         333,
		"base_defense":        444,
		"base_speed":          555,
		"crit_rate":           20,
		"leader_skill":        nil,
		"tags":                []any{"oblivion"},
		"community_summaries": []any{},
		"stats":               nil,
	}
	status, updated := stack.jsonRequest(t, "PUT", "/api/admin/monsters/990001", updatePayload, stack.token)
	if status != 200 {
		t.Fatalf("update monster failed: %d", status)
	}
	monster = jsonMap(t, updated["monster"], "monster")
	if monster["name"] != "Admin Test Monster Updated" || monster["element"] != "fire" ||
		jsonInt(t, monster["base_hp"], "hp") != 22222 || monster["stats"] != nil ||
		len(jsonSlice(t, monster["community_summaries"], "summaries")) != 0 {
		t.Fatalf("updated monster fields wrong: %v", monster)
	}

	// Nightmare CRUD.
	status, nmResp := stack.jsonRequest(t, "POST", "/api/admin/nightmare", map[string]any{
		"monster_id": 990001, "opponent1_monster_id": 20511, "opponent2_monster_id": 20505,
		"win_rate": 0.5, "win_total": 1, "pick_total": 2,
	}, stack.token)
	if status != 200 {
		t.Fatalf("create nightmare failed: %d %v", status, nmResp)
	}
	nm := jsonMap(t, nmResp["nightmare"], "nightmare")
	nmID := jsonInt(t, nm["id"], "nightmare id")
	if nm["opponent1_name"] == nil || nm["opponent2_name"] == nil {
		t.Fatalf("nightmare opponent names missing: %v", nm)
	}
	status, nmResp = stack.jsonRequest(t, "PUT", "/api/admin/nightmare/"+fmt.Sprint(nmID), map[string]any{
		"monster_id": 990001, "opponent1_monster_id": 20511, "opponent2_monster_id": 20505,
		"win_rate": 0.75, "win_total": 2, "pick_total": 3,
	}, stack.token)
	if status != 200 || jsonMap(t, nmResp["nightmare"], "nightmare")["win_total"] != float64(2) {
		t.Fatalf("update nightmare failed: %d %v", status, nmResp)
	}
	_, nmList := stack.jsonRequest(t, "GET", "/api/admin/nightmare?monster_id=990001", nil, stack.token)
	if len(jsonSlice(t, nmList["nightmares"], "nightmares")) != 1 {
		t.Fatalf("admin nightmare list is wrong")
	}
	_, public = stack.jsonRequest(t, "GET", "/api/search?monster_id=990001&embed_images=none", nil, stack.token)
	if len(jsonSlice(t, jsonMap(t, public["monster"], "monster")["nightmare_picks"], "picks")) != 1 {
		t.Fatalf("public nightmare picks missing")
	}
	status, _ = stack.jsonRequest(t, "DELETE", "/api/admin/nightmare/"+fmt.Sprint(nmID), nil, stack.token)
	if status != 200 {
		t.Fatalf("delete nightmare failed: %d", status)
	}

	// Icon upload, serving, matcher update, and delete.
	rawIcon := stack.assetBytes(t, "20505.png")
	status, iconResp := stack.jsonRequest(t, "PUT", "/api/admin/monsters/990001/icon", map[string]any{
		"image_base64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(rawIcon),
		"filename":     "uploaded-test.png",
	}, stack.token)
	if status != 200 {
		t.Fatalf("upload icon failed: %d %v", status, iconResp)
	}
	iconMonster := jsonMap(t, jsonMap(t, iconResp["monster"], "monster")["icon"], "icon")
	if iconMonster["filename"] != "990001.png" ||
		iconMonster["source_filename"] != "uploaded-test.png" ||
		iconMonster["url"] != "/images/990001.png" {
		t.Fatalf("uploaded icon metadata wrong: %v", iconMonster)
	}
	served := doRequest(t, stack.srv, "GET", "/images/990001.png", nil, nil)
	if served.status != 200 || served.header.Get("Content-Type") != "image/png" {
		t.Fatalf("uploaded icon not served: %d %s", served.status, served.header.Get("Content-Type"))
	}
	_, imageResult := stack.jsonRequest(t, "POST", "/api/search", map[string]any{
		"image_base64": base64.StdEncoding.EncodeToString(rawIcon),
		"embed_images": "none",
		"top_k":        20,
	}, stack.token)
	foundNewIcon := false
	for _, item := range jsonSlice(t, imageResult["candidates"], "candidates") {
		if jsonInt(t, jsonMap(t, item, "candidate")["monster_id"], "id") == 990001 {
			foundNewIcon = true
		}
	}
	if !foundNewIcon {
		t.Fatalf("new icon did not enter matcher candidates")
	}
	status, iconResp = stack.jsonRequest(t, "DELETE", "/api/admin/monsters/990001/icon", nil, stack.token)
	if status != 200 || jsonMap(t, iconResp["monster"], "monster")["icon"] != nil {
		t.Fatalf("delete icon failed: %d %v", status, iconResp)
	}
	placeholder := doRequest(t, stack.srv, "GET", "/images/990001.png", nil, nil)
	if placeholder.status != 200 || placeholder.header.Get("X-Placeholder") != "1" {
		t.Fatalf("deleted icon should fall back to placeholder")
	}

	// Error handling.
	duplicatePayload := map[string]any{
		"id": 990001, "name": "Duplicate", "element": "water",
		"tags": []any{"aoe_immunity"},
	}
	status, _ = stack.jsonRequest(t, "POST", "/api/admin/monsters", duplicatePayload, stack.token)
	if status != 409 {
		t.Fatalf("duplicate monster should be 409, got %d", status)
	}
	badTagPayload := map[string]any{"id": 990002, "name": "Bad Tag", "element": "water", "tags": []any{"missing_tag"}}
	status, _ = stack.jsonRequest(t, "POST", "/api/admin/monsters", badTagPayload, stack.token)
	if status != 400 {
		t.Fatalf("unknown tag should be 400, got %d", status)
	}
	status, _ = stack.jsonRequest(t, "GET", "/api/admin/monsters/999999999", nil, stack.token)
	if status != 404 {
		t.Fatalf("missing monster should be 404, got %d", status)
	}
	rawBody := doRequest(t, stack.srv, "POST", "/api/admin/monsters", []byte("{bad"),
		map[string]string{
			"Content-Type": "application/json",
			"X-Auth-Token": stack.token,
		})
	if rawBody.status != 400 {
		t.Fatalf("invalid admin JSON should be 400, got %d", rawBody.status)
	}

	// Delete the monster and the now-unused family it auto-created.
	status, _ = stack.jsonRequest(t, "DELETE", "/api/admin/monsters/990001", nil, stack.token)
	if status != 200 {
		t.Fatalf("delete monster failed: %d", status)
	}
	status, _ = stack.jsonRequest(t, "GET", "/api/search?monster_id=990001", nil, stack.token)
	// /api/search returns 200 with matched=false for an unknown id.
	if status != 200 {
		t.Fatalf("public search after delete status=%d", status)
	}
	status, _ = stack.jsonRequest(t, "GET", "/api/admin/monsters/990001", nil, stack.token)
	if status != 404 {
		t.Fatalf("deleted monster should 404, got %d", status)
	}
	for _, table := range []string{
		"monster_tag_links", "monster_community_summaries", "monster_stat_rows", "monster_assets",
	} {
		var count int
		if err := stack.handle.QueryRow(
			"SELECT COUNT(*) FROM " + table + " WHERE monster_id = 990001").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("cascade failed for %s: %d rows left", table, count)
		}
	}
	var nightmareLeft int
	if err := stack.handle.QueryRow(`SELECT COUNT(*) FROM nightmare_matchups
		WHERE monster_id = 990001 OR opponent1_monster_id = 990001 OR opponent2_monster_id = 990001`).Scan(&nightmareLeft); err != nil {
		t.Fatal(err)
	}
	if nightmareLeft != 0 {
		t.Fatalf("cascade failed for nightmare_matchups: %d rows left", nightmareLeft)
	}
	status, _ = stack.jsonRequest(t, "DELETE", "/api/admin/families/"+fmt.Sprint(familyID), nil, stack.token)
	if status != 200 {
		t.Fatalf("delete auto-created family failed: %d", status)
	}
}
