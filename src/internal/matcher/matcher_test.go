package matcher

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sherry0429/summonerswarwiki/src/internal/imgutil"
)

const repoRoot = "../../.."

func repoImages() map[int]string {
	entries, err := os.ReadDir(filepath.Join(repoRoot, "bak", "images"))
	if err != nil {
		panic(err)
	}
	out := make(map[int]string)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		stem := strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))
		if ext != ".png" && ext != ".webp" && ext != ".jpg" && ext != ".jpeg" {
			continue
		}
		id, err := strconv.Atoi(stem)
		if err != nil {
			continue
		}
		out[id] = entry.Name()
	}
	return out
}

var (
	testMatcherOnce sync.Once
	testMatcher     *Matcher
)

func newTestMatcher(t *testing.T) *Matcher {
	t.Helper()
	testMatcherOnce.Do(func() {
		images := repoImages()
		loader := func(name string) ([]byte, error) {
			return os.ReadFile(filepath.Join(repoRoot, "bak", "images", name))
		}
		testMatcher = New(images, loader, nil)
	})
	return testMatcher
}

func loadTestImage(t *testing.T, id int) image.Image {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, "bak", "images", fmt.Sprintf("%d.png", id)))
	if err != nil {
		t.Fatal(err)
	}
	img, err := imgutil.DecodeBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func TestExactMatches(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the full icon index")
	}
	m := newTestMatcher(t)
	if m.Len() < 1900 {
		t.Fatalf("expected full index, got %d", m.Len())
	}
	for _, id := range []int{20505, 20511, 35913, 31315, 13812, 16811, 23114, 32213} {
		result := m.Search(loadTestImage(t, id), 5, nil)
		if len(result.Candidates) == 0 {
			t.Fatalf("no candidates for %d", id)
		}
		if result.Candidates[0].MonsterID != id {
			t.Errorf("exact %d: top=%d candidates=%v", id, result.Candidates[0].MonsterID, debugCandidates(result.Candidates))
		}
		if result.Candidates[0].ColourScore <= 0.7 {
			t.Errorf("exact %d: colour score %.4f", id, result.Candidates[0].ColourScore)
		}
	}
}

func TestDuplicateIconGroup(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the full icon index")
	}
	m := newTestMatcher(t)
	result := m.Search(loadTestImage(t, 1000102), 5, nil)
	ids := map[int]bool{}
	same := false
	for _, c := range result.Candidates {
		ids[c.MonsterID] = true
		if c.SameIcon {
			same = true
		}
	}
	if !ids[1000102] || !ids[1000112] {
		t.Fatalf("expected duplicate group, got %v", debugCandidates(result.Candidates))
	}
	if !result.Ambiguous || !same {
		t.Fatalf("expected ambiguous same-icon result")
	}
}

func TestTileFixturesDetected(t *testing.T) {
	dir := filepath.Join(repoRoot, "tests", "fixtures", "tiles")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skip("tile fixtures not available")
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".png") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		img, err := imgutil.DecodeBytes(raw)
		if err != nil {
			t.Fatal(err)
		}
		detected, metrics := imgutil.DetectMonsterTile(img)
		if !detected {
			t.Errorf("%s: not detected, metrics=%+v", entry.Name(), metrics)
		}
	}
}

func TestPillowFixtures(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the full icon index")
	}
	dir := filepath.Join(repoRoot, "tests", "fixtures", "matcher")
	rawManifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Skip("matcher fixtures not available")
	}
	var manifest map[string]int
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatal(err)
	}
	m := newTestMatcher(t)
	for name, expected := range manifest {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		img, err := imgutil.DecodeBytes(raw)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		result := m.Search(img, 5, nil)
		if len(result.Candidates) == 0 {
			t.Fatalf("%s: no candidates", name)
		}
		if result.Candidates[0].MonsterID != expected {
			t.Errorf("%s: expected %d, got %v", name, expected, debugCandidates(result.Candidates))
		}
	}
}

func TestNonMonsterImagesAreNotVerified(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the full icon index")
	}
	m := newTestMatcher(t)
	rng := rand.New(rand.NewSource(7))
	noise := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			noise.SetRGBA(x, y, color.RGBA{
				R: uint8(rng.Intn(256)),
				G: uint8(rng.Intn(256)),
				B: uint8(rng.Intn(256)),
				A: 255,
			})
		}
	}
	result := m.Search(noise, 5, nil)
	if result.Verified() {
		t.Fatalf("noise unexpectedly verified: %v", debugCandidates(result.Candidates))
	}
	if len(result.Candidates) == 0 || result.Candidates[0].VerifyHashScore >= 0.65 {
		t.Fatalf("noise verify score: %v", debugCandidates(result.Candidates))
	}
}

func debugCandidates(cs []Candidate) string {
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "(%d score=%.4f colour=%.4f verify=%.4f same=%v) ", c.MonsterID, c.Score, c.ColourScore, c.VerifyHashScore, c.SameIcon)
	}
	return b.String()
}
