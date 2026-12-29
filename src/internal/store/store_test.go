package store

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sherry0429/summonerswarwiki/src/internal/db"
)

const testRepoRoot = "../../.."

var sharedStore *Store

func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "sw-store-test-*")
	if err != nil {
		panic(err)
	}
	dbPath := filepath.Join(tmp, "summonerswar.db")
	if err := copyFile(filepath.Join(testRepoRoot, "src", "db", "summonerswar.db"), dbPath); err != nil {
		panic(err)
	}
	handle, err := db.OpenReadOnly(dbPath)
	if err != nil {
		panic(err)
	}
	placeholder, _ := os.ReadFile(filepath.Join(testRepoRoot, "src", "web", "placeholder.svg"))
	store, err := New(Options{
		DB:             handle,
		DBPath:         dbPath,
		DBExternal:     true,
		DatabaseName:   "summonerswar.db",
		PlaceholderSVG: placeholder,
	})
	if err != nil {
		handle.Close()
		os.RemoveAll(tmp)
		panic(err)
	}
	sharedStore = store
	code := m.Run()
	handle.Close()
	os.RemoveAll(tmp)
	os.Exit(code)
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

func copySeedDB(t *testing.T) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "summonerswar.db")
	if err := copyFile(filepath.Join(testRepoRoot, "src", "db", "summonerswar.db"), dbPath); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func openStore(t *testing.T, dbPath string) (*Store, *sql.DB) {
	t.Helper()
	handle, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	placeholder, _ := os.ReadFile(filepath.Join(testRepoRoot, "src", "web", "placeholder.svg"))
	store, err := New(Options{
		DB:             handle,
		DBPath:         dbPath,
		DBExternal:     true,
		DatabaseName:   "summonerswar.db",
		PlaceholderSVG: placeholder,
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, handle
}

func ptr[T any](value T) *T { return &value }

func asMap(t *testing.T, value any, label string) map[string]any {
	t.Helper()
	out, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("%s: expected map, got %T", label, value)
	}
	return out
}

func asSlice(t *testing.T, value any, label string) []any {
	t.Helper()
	switch v := value.(type) {
	case []any:
		return v
	case []string:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = item
		}
		return out
	default:
		t.Fatalf("%s: expected array, got %T", label, value)
		return nil
	}
}

func intOf(t *testing.T, value any, label string) int {
	t.Helper()
	switch v := value.(type) {
	case int:
		return v
	case *int:
		if v == nil {
			t.Fatalf("%s: nil int", label)
		}
		return *v
	default:
		t.Fatalf("%s: expected int, got %T", label, value)
		return 0
	}
}

func stringOf(t *testing.T, value any, label string) string {
	t.Helper()
	switch v := value.(type) {
	case string:
		return v
	case *string:
		if v == nil {
			t.Fatalf("%s: nil string", label)
		}
		return *v
	default:
		t.Fatalf("%s: expected string, got %T", label, value)
		return ""
	}
}

func floatOf(t *testing.T, value any, label string) float64 {
	t.Helper()
	switch v := value.(type) {
	case float64:
		return v
	case *float64:
		if v == nil {
			t.Fatalf("%s: nil float", label)
		}
		return *v
	default:
		t.Fatalf("%s: expected float, got %T", label, value)
		return 0
	}
}

func TestStatusCounts(t *testing.T) {
	status := sharedStore.Status()
	if got := intOf(t, status["monsters"], "monsters"); got < 1200 {
		t.Fatalf("monsters=%d", got)
	}
	if got := intOf(t, status["icons"], "icons"); got < 1200 {
		t.Fatalf("icons=%d", got)
	}
	if got := intOf(t, status["stats"], "stats"); got < 900 {
		t.Fatalf("stats=%d", got)
	}
	if got := intOf(t, status["tagged"], "tagged"); got < 1000 {
		t.Fatalf("tagged=%d", got)
	}
	if got := intOf(t, status["duplicate_icon_groups"], "duplicate groups"); got != 8 {
		t.Fatalf("duplicate groups=%d", got)
	}
	if got := intOf(t, status["image_errors"], "image errors"); got != 0 {
		t.Fatalf("image errors=%d", got)
	}
	if status["database"] != "summonerswar.db" {
		t.Fatalf("database=%v", status["database"])
	}
}

func TestListFiltersSortingPagination(t *testing.T) {
	payload, err := sharedStore.List(ListOptions{
		Sort:   "hp",
		Order:  "desc",
		Limit:  ptr(10),
		Offset: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if intOf(t, payload["total"], "total") < 1200 {
		t.Fatalf("unexpected total: %v", payload["total"])
	}
	if payload["sort"] != "hp" || payload["order"] != "desc" {
		t.Fatalf("unexpected sort/order: %v %v", payload["sort"], payload["order"])
	}
	page1 := asSlice(t, payload["monsters"], "monsters")
	if len(page1) != 10 {
		t.Fatalf("page1 len=%d", len(page1))
	}
	last := -1
	for i, item := range page1 {
		monster := asMap(t, item, "monster")
		hp := intOf(t, monster["base_hp"], "base_hp")
		if i > 0 && hp > last {
			t.Fatalf("hp not descending at %d", i)
		}
		last = hp
		if monster["image_url"] == "" || monster["image_available"] != true {
			t.Fatalf("image metadata missing for %v", monster["monster_id"])
		}
	}
	page2, err := sharedStore.List(ListOptions{
		Sort:   "hp",
		Order:  "desc",
		Limit:  ptr(10),
		Offset: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	page2Items := asSlice(t, page2["monsters"], "monsters")
	if asMap(t, page1[0], "page1")["monster_id"] == asMap(t, page2Items[0], "page2")["monster_id"] {
		t.Fatalf("pagination returned the same first monster")
	}

	asc, err := sharedStore.List(ListOptions{
		Sort:  "hp",
		Order: "asc",
		Limit: ptr(3),
	})
	if err != nil {
		t.Fatal(err)
	}
	ascItems := asSlice(t, asc["monsters"], "monsters")
	for i := 1; i < len(ascItems); i++ {
		prev := intOf(t, asMap(t, ascItems[i-1], "monster")["base_hp"], "base_hp")
		cur := intOf(t, asMap(t, ascItems[i], "monster")["base_hp"], "base_hp")
		if cur < prev {
			t.Fatalf("hp not ascending")
		}
	}

	filtered, err := sharedStore.List(ListOptions{
		Elements: []string{"water"},
		Stars:    []string{"5"},
		Limit:    ptr(5),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range asSlice(t, filtered["monsters"], "monsters") {
		monster := asMap(t, item, "monster")
		if stringOf(t, monster["element"], "element") != "Water" || intOf(t, monster["natural_stars"], "stars") != 5 {
			t.Fatalf("filter mismatch: %v", monster)
		}
	}

	for _, tag := range []string{"aoe_immunity", "群体免疫", "oblivion"} {
		result, err := sharedStore.List(ListOptions{Tags: []string{tag}, Limit: ptr(10)})
		if err != nil {
			t.Fatal(err)
		}
		if intOf(t, result["total"], "total") == 0 {
			t.Fatalf("tag %q matched nothing", tag)
		}
		want := tag
		for key, label := range sharedStore.tagLabels {
			if label == tag {
				want = key
				break
			}
		}
		for _, item := range asSlice(t, result["monsters"], "monsters") {
			monster := asMap(t, item, "monster")
			found := false
			for _, tagItem := range asSlice(t, monster["tags"], "tags") {
				if asMap(t, tagItem, "tag")["key"] == want {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("tag filter %q not respected", tag)
			}
		}
	}

	queryResult, err := sharedStore.List(ListOptions{Query: ptr("群体免疫"), Limit: ptr(10)})
	if err != nil {
		t.Fatal(err)
	}
	if intOf(t, queryResult["total"], "total") == 0 {
		t.Fatalf("tag text query matched nothing")
	}
	filters := asMap(t, queryResult["filters"], "filters")
	if filters["query"] != "群体免疫" {
		t.Fatalf("filters.query=%v", filters["query"])
	}

	all, err := sharedStore.List(ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(asSlice(t, all["monsters"], "monsters")) != intOf(t, all["total"], "total") {
		t.Fatalf("unlimited list should contain every total row")
	}
}

func TestNameSearch(t *testing.T) {
	status, payload, err := sharedStore.Search(SearchRequest{
		Name:  ptr("Bastet"),
		Embed: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	if status != 200 || payload["matched"] != true || payload["match_type"] != "name" {
		t.Fatalf("unexpected name response: %v %v", status, payload["matched"])
	}
	monster := asMap(t, payload["monster"], "monster")
	if monster["name"] != "Bastet" {
		t.Fatalf("name=%v", monster["name"])
	}
	if monster["image_url"] == "" || monster["image_url"] == "/static/placeholder.svg" {
		t.Fatalf("image_url=%v", monster["image_url"])
	}
	if monster["tags"] == nil || len(asSlice(t, monster["tags"], "tags")) == 0 {
		t.Fatalf("expected tags")
	}
	if monster["pick_rate"] == nil {
		t.Fatalf("expected stats")
	}
	if monster["image"].(map[string]any)["base64"] != nil {
		t.Fatalf("embed none should not include base64")
	}

	status, payload, err = sharedStore.Search(SearchRequest{Name: ptr("Desert Queen"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	records := asSlice(t, payload["monsters"], "monsters")
	if status != 200 || len(records) < 5 {
		t.Fatalf("Desert Queen records=%d", len(records))
	}

	_, payload, err = sharedStore.Search(SearchRequest{
		Name:  ptr("ThisMonsterDoesNotExist12345"),
		Embed: "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload["matched"] != false || len(asSlice(t, payload["monsters"], "monsters")) != 0 {
		t.Fatalf("expected no match")
	}

	_, payload, err = sharedStore.Search(SearchRequest{Name: ptr("Bastt"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if payload["matched"] != false || len(asSlice(t, payload["suggestions"], "suggestions")) == 0 {
		t.Fatalf("expected close-name suggestions")
	}

	status, payload, err = sharedStore.Search(SearchRequest{Name: ptr("   ")})
	if err != nil {
		t.Fatal(err)
	}
	if status != 400 || payload["matched"] != false {
		t.Fatalf("whitespace-only name should be a bad request")
	}
}

func TestIDSearchAndNightmare(t *testing.T) {
	status, payload, err := sharedStore.Search(SearchRequest{
		MonsterID:      ptr("20511"),
		Embed:          "none",
		NightmareLimit: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if status != 200 || payload["matched"] != true || payload["match_type"] != "id" {
		t.Fatalf("unexpected id response")
	}
	monster := asMap(t, payload["monster"], "monster")
	if intOf(t, monster["monster_id"], "monster_id") != 20511 {
		t.Fatalf("monster_id=%v", monster["monster_id"])
	}
	picks := asSlice(t, monster["nightmare_picks"], "picks")
	if len(picks) != 3 {
		t.Fatalf("picks=%d", len(picks))
	}
	total := intOf(t, monster["nightmare_total"], "nightmare_total")
	if total <= 3 || intOf(t, monster["nightmare_returned"], "returned") != 3 {
		t.Fatalf("nightmare total/returned: %v %v", monster["nightmare_total"], monster["nightmare_returned"])
	}
	first := asMap(t, picks[0], "pick")
	opponent := asMap(t, first["opponent1"], "opponent1")
	if opponent["name"] == nil || opponent["image_url"] == "" || opponent["pick_rate"] == nil {
		t.Fatalf("opponent details missing: %v", opponent)
	}
	if intOf(t, first["pick_total"], "pick_total") <= 0 {
		t.Fatalf("pick_total=%v", first["pick_total"])
	}
	if payload["nightmare_picks"] == nil {
		t.Fatalf("top-level nightmare_picks alias missing")
	}
	if monster["image"].(map[string]any)["base64"] != nil {
		t.Fatalf("embed none should leave primary base64 nil")
	}

	_, allPayload, err := sharedStore.Search(SearchRequest{
		MonsterID:      ptr("#20511"),
		Embed:          "none",
		NightmareLimit: 0,
	})
	if err != nil {
		t.Fatal(err)
	}
	allMonster := asMap(t, allPayload["monster"], "monster")
	if got := len(asSlice(t, allMonster["nightmare_picks"], "picks")); got != 20 {
		t.Fatalf("nightmare_limit=0 returned %d", got)
	}
	if intOf(t, allMonster["nightmare_total"], "total") != 20 {
		t.Fatalf("nightmare total should be 20")
	}

	status, payload, err = sharedStore.Search(SearchRequest{MonsterID: ptr("abc")})
	if err != nil {
		t.Fatal(err)
	}
	if status != 400 || payload["matched"] != false || payload["error"] == nil {
		t.Fatalf("invalid id should be a bad request")
	}

	status, payload, err = sharedStore.Search(SearchRequest{MonsterID: ptr("999999999")})
	if err != nil {
		t.Fatal(err)
	}
	if status != 200 || payload["matched"] != false || len(asSlice(t, payload["notes"], "notes")) == 0 {
		t.Fatalf("unknown id should report not found")
	}
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImageSearch(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testRepoRoot, "bak", "images", "20505.png"))
	if err != nil {
		t.Fatal(err)
	}
	status, payload, err := sharedStore.Search(SearchRequest{
		RawImage:       raw,
		Embed:          "none",
		TopK:           8,
		NightmareLimit: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if status != 200 || payload["matched"] != true || payload["match_type"] != "image" {
		t.Fatalf("image search failed: %v", payload["error"])
	}
	if payload["verified"] != true {
		t.Fatalf("exact icon should verify")
	}
	records := asSlice(t, payload["monsters"], "monsters")
	monster := asMap(t, records[0], "monster")
	if intOf(t, monster["monster_id"], "monster_id") != 20515 {
		t.Fatalf("top id=%v", monster["monster_id"])
	}
	if confidence := floatOf(t, payload["confidence"], "confidence"); confidence < 90 {
		t.Fatalf("confidence=%v", confidence)
	}
	if len(asSlice(t, payload["candidates"], "candidates")) <= 1 {
		t.Fatalf("expected multiple candidates")
	}
	if monster["image"].(map[string]any)["base64"] != nil {
		t.Fatalf("embed none should leave base64 nil")
	}
	if payload["score"] == nil || payload["margin"] == nil || payload["verify_hash_score"] == nil {
		t.Fatalf("image scores missing")
	}

	// Default embed mode includes primary and nightmare opponent images.
	_, payload, err = sharedStore.Search(SearchRequest{MonsterID: ptr("20511")})
	if err != nil {
		t.Fatal(err)
	}
	monster = asMap(t, asMap(t, payload["monster"], "monster"), "monster")
	imgObj := asMap(t, monster["image"], "image")
	if !strings.HasPrefix(imgObj["base64"].(string), "data:image/png;base64,") {
		t.Fatalf("default embed should include base64")
	}
	if payload["image_base64"] == nil || monster["image_base64"] == nil {
		t.Fatalf("top-level/record image_base64 missing")
	}
	pick := asMap(t, asSlice(t, monster["nightmare_picks"], "picks")[0], "pick")
	opponent := asMap(t, pick["opponent1"], "opponent1")
	if opponent["image_base64"] == nil || opponent["image"].(map[string]any)["base64"] == nil {
		t.Fatalf("nightmare opponent images should be embedded")
	}

	_, payload, err = sharedStore.Search(SearchRequest{MonsterID: ptr("20511"), Embed: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	monster = asMap(t, payload["monster"], "monster")
	if monster["image"].(map[string]any)["base64"] == nil {
		t.Fatalf("primary embed should include primary base64")
	}
	pick = asMap(t, asSlice(t, monster["nightmare_picks"], "picks")[0], "pick")
	if asMap(t, pick["opponent1"], "opponent1")["image_base64"] != nil {
		t.Fatalf("primary embed should not embed opponents")
	}

	// Duplicate icons are reported as a group.
	rawDup, err := os.ReadFile(filepath.Join(testRepoRoot, "bak", "images", "1000102.png"))
	if err != nil {
		t.Fatal(err)
	}
	_, payload, err = sharedStore.Search(SearchRequest{RawImage: rawDup, Embed: "none", TopK: 8})
	if err != nil {
		t.Fatal(err)
	}
	foundDup := false
	for _, item := range asSlice(t, payload["candidates"], "candidates") {
		candidate := asMap(t, item, "candidate")
		if intOf(t, candidate["monster_id"], "id") == 1000112 && candidate["same_icon"] == true {
			foundDup = true
		}
	}
	if !foundDup {
		t.Fatalf("duplicate icon group not reported")
	}
	notes := asSlice(t, payload["notes"], "notes")
	foundNote := false
	for _, note := range notes {
		if strings.Contains(note.(string), "相同图标") {
			foundNote = true
		}
	}
	if !foundNote {
		t.Fatalf("duplicate note missing: %v", notes)
	}

	// Non-monster image must not verify.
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
	status, payload, err = sharedStore.Search(SearchRequest{
		RawImage: encodePNG(t, noise),
		Embed:    "none",
	})
	if err != nil {
		t.Fatal(err)
	}
	if status != 200 || payload["matched"] != false || payload["verified"] != false {
		t.Fatalf("noise should be rejected")
	}
	foundStructNote := false
	for _, note := range asSlice(t, payload["notes"], "notes") {
		if strings.Contains(note.(string), "结构校验") {
			foundStructNote = true
		}
	}
	if !foundStructNote {
		t.Fatalf("structural verification note missing")
	}

	status, payload, err = sharedStore.Search(SearchRequest{ImageBase64: ptr("!!!not-base64!!!")})
	if err != nil {
		t.Fatal(err)
	}
	if status != 400 || payload["matched"] != false || payload["error"] == nil {
		t.Fatalf("invalid base64 should fail")
	}
	status, payload, err = sharedStore.Search(SearchRequest{ImageBase64: ptr("   ")})
	if err != nil {
		t.Fatal(err)
	}
	if status != 400 || payload["error"] != "empty image_base64" {
		t.Fatalf("whitespace base64 error=%v", payload["error"])
	}
	status, payload, err = sharedStore.Search(SearchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if status != 400 || payload["error"] == nil {
		t.Fatalf("missing parameters should be a bad request")
	}
}

func TestTileFixturesUseElementFirstSearch(t *testing.T) {
	dir := filepath.Join(testRepoRoot, "tests", "fixtures", "tiles")
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Skip("tile fixtures not available")
	}
	var manifest map[string]int
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	for name, expected := range manifest {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		status, payload, err := sharedStore.Search(SearchRequest{RawImage: raw, Embed: "none", TopK: 5})
		if err != nil {
			t.Fatal(err)
		}
		if status != 200 || payload["matched"] != true || payload["verified"] != true {
			t.Fatalf("%s: expected verified match, got matched=%v verified=%v",
				name, payload["matched"], payload["verified"])
		}
		monster := asMap(t, asSlice(t, payload["monsters"], "monsters")[0], "monster")
		if intOf(t, monster["monster_id"], "monster_id") != expected {
			t.Fatalf("%s: expected %d, got %v", name, expected, monster["monster_id"])
		}
	}
}

func TestMissingIconPlaceholder(t *testing.T) {
	dbPath := copySeedDB(t)
	handle, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Exec(`DELETE FROM monster_assets WHERE monster_id != 20511`); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	store, _ := openStore(t, dbPath)
	status := store.Status()
	if intOf(t, status["icons"], "icons") != 1 {
		t.Fatalf("icons=%v", status["icons"])
	}
	if intOf(t, status["missing_icons"], "missing") < 1 {
		t.Fatalf("missing_icons=%v", status["missing_icons"])
	}
	_, payload, err := store.Search(SearchRequest{MonsterID: ptr("20505"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	monster := asMap(t, payload["monster"], "monster")
	img := asMap(t, monster["image"], "image")
	if monster["image_available"] != false || img["available"] != false {
		t.Fatalf("icon should be unavailable")
	}
	if img["filename"] != nil || img["url"] != "/static/placeholder.svg" || img["base64"] != nil {
		t.Fatalf("placeholder shape wrong: %v", img)
	}

	query, err := os.ReadFile(filepath.Join(testRepoRoot, "bak", "images", "20505.png"))
	if err != nil {
		t.Fatal(err)
	}
	_, payload, err = store.Search(SearchRequest{RawImage: query, Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range asSlice(t, payload["candidates"], "candidates") {
		if intOf(t, asMap(t, item, "candidate")["monster_id"], "id") == 20505 {
			t.Fatalf("unindexed icon should not be a candidate")
		}
	}
}

func TestDynamicImageIndex(t *testing.T) {
	dbPath := copySeedDB(t)
	handle, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Exec(`DELETE FROM monster_assets WHERE monster_id != 20515`); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	store, handle := openStore(t, dbPath)

	_, before, err := store.Search(SearchRequest{MonsterID: ptr("20515"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if asMap(t, before["monster"], "monster")["image_available"] != true {
		t.Fatalf("seed icon should be available")
	}

	// Removing the asset directly in SQL must be picked up by the freshness
	// check on the next request.
	if _, err := handle.Exec(`DELETE FROM monster_assets WHERE monster_id = 20515`); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.lastCheck = store.lastCheck.Add(-2 * time.Second)
	store.mu.Unlock()
	_, after, err := store.Search(SearchRequest{MonsterID: ptr("20515"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if asMap(t, after["monster"], "monster")["image_available"] != false {
		t.Fatalf("icon should be missing after external DB change")
	}

	// Admin icon replacement rebuilds the matcher and restores the asset.
	icon, err := os.ReadFile(filepath.Join(testRepoRoot, "bak", "images", "20505.png"))
	if err != nil {
		t.Fatal(err)
	}
	detail, err := store.AdminSetIcon(20515, icon, "uploaded.png")
	if err != nil {
		t.Fatal(err)
	}
	if detail["icon"] == nil {
		t.Fatalf("icon upload did not return asset details")
	}
	_, restored, err := store.Search(SearchRequest{MonsterID: ptr("20515"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	monster := asMap(t, restored["monster"], "monster")
	if monster["image_available"] != true || monster["image_url"] != "/images/20515.png" {
		t.Fatalf("icon should be restored: %v", monster["image_url"])
	}
	_, result, err := store.Search(SearchRequest{RawImage: icon, Embed: "none", TopK: 5})
	if err != nil {
		t.Fatal(err)
	}
	top := asMap(t, asSlice(t, result["monsters"], "monsters")[0], "monster")
	if intOf(t, top["monster_id"], "monster_id") != 20515 {
		t.Fatalf("new icon should be matchable")
	}
}

func TestBase64Decoding(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testRepoRoot, "bak", "images", "20511.png"))
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	_, payload, err := sharedStore.Search(SearchRequest{
		ImageBase64: ptr("data:image/png;base64," + encoded),
		Embed:       "none",
		TopK:        5,
	})
	if err != nil {
		t.Fatal(err)
	}
	top := asMap(t, asSlice(t, payload["monsters"], "monsters")[0], "monster")
	if intOf(t, top["monster_id"], "monster_id") != 20511 {
		t.Fatalf("data URL match failed")
	}
	// URL-safe base64 without padding must work as well.
	rawURL := base64.RawURLEncoding.EncodeToString(raw)
	_, payload, err = sharedStore.Search(SearchRequest{
		ImageBase64: ptr(rawURL),
		Embed:       "none",
		TopK:        5,
	})
	if err != nil {
		t.Fatal(err)
	}
	top = asMap(t, asSlice(t, payload["monsters"], "monsters")[0], "monster")
	if intOf(t, top["monster_id"], "monster_id") != 20511 {
		t.Fatalf("URL-safe base64 match failed")
	}
}

func TestAwakenedIdentityAndDisplayNames(t *testing.T) {
	_, payload, err := sharedStore.Search(SearchRequest{MonsterID: ptr("17405"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	monster := asMap(t, payload["monster"], "monster")
	if monster["name"] != "Rahul" || monster["display_name"] != "Rahul" {
		t.Fatalf("base-form name should be awakened: %v / %v", monster["name"], monster["display_name"])
	}
	if intOf(t, monster["monster_id"], "monster_id") != 17415 {
		t.Fatalf("base-form id should resolve to awakened profile: %v", monster["monster_id"])
	}
	if family, ok := monster["family_name"].(*string); !ok || family == nil || *family != "Beast Monk" {
		t.Fatalf("family_name=%v", monster["family_name"])
	}
	if sharedStore.images[17405].SHA256 != sharedStore.images[17415].SHA256 {
		t.Fatalf("base-form avatar should use the awakened icon")
	}

	_, payload, err = sharedStore.Search(SearchRequest{MonsterID: ptr("30012"), Embed: "none"})
	if err != nil {
		t.Fatal(err)
	}
	monster = asMap(t, payload["monster"], "monster")
	if monster["name"] != "7R1X" {
		t.Fatalf("official awakened name changed: %v", monster["name"])
	}
	if monster["display_name"] != "Hacker" {
		t.Fatalf("stylized name should display as the base family: %v", monster["display_name"])
	}

	listing, err := sharedStore.List(ListOptions{Query: ptr("Beast Monk")})
	if err != nil {
		t.Fatal(err)
	}
	if total := intOf(t, listing["total"], "total"); total != 5 {
		t.Fatalf("pre-awakening duplicates should be hidden, got %d", total)
	}
	for _, item := range asSlice(t, listing["monsters"], "monsters") {
		id := intOf(t, asMap(t, item, "monster")["monster_id"], "monster_id")
		if id%100 < 10 {
			t.Fatalf("base-form monster leaked into list: %d", id)
		}
	}
}
