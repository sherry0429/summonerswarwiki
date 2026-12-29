// Package matcher builds an in-memory fingerprint index over monster icons and
// ranks uploaded images against it.
package matcher

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/sherry0429/summonerswarwiki/src/internal/imgutil"
)

// Candidate is one ranked image match.
type Candidate struct {
	MonsterID       int
	Score           float64
	ColourScore     float64
	HashScore       float64
	VerifyHashScore float64
	Rank            int
	SameIcon        bool
}

// MatchResult is the outcome of an image search.
type MatchResult struct {
	Candidates  []Candidate
	Ambiguous   bool
	TopIDs      []int
	Margin      float64
	ElapsedMS   float64
	Tile        bool
	TileMetrics imgutil.TileMetrics
}

// Verified reports whether the best candidate passes the structural gate.
func (r *MatchResult) Verified() bool {
	if r == nil || len(r.Candidates) == 0 {
		return false
	}
	best := r.Candidates[0]
	if best.Score < imgutil.MinMatchScore {
		return false
	}
	if r.Tile {
		return true
	}
	return best.VerifyHashScore >= imgutil.VerifyHashThreshold
}

// ImageLoader returns the encoded bytes of an icon by file name.
type ImageLoader func(name string) ([]byte, error)

// Matcher is an immutable fingerprint index.
type Matcher struct {
	ids        []int
	idToRow    map[int]int
	colour     []float32
	hash       []int8
	hashCrops  []int8
	iconGroups map[int][]int
	dupGroups  [][]int
	errors     map[int]string
	buildSecs  float64
	crops      int
	featureDim int
}

// New builds an index over the supplied icons. Map values are file names.
func New(images map[int]string, load ImageLoader, logf func(string)) *Matcher {
	started := time.Now()
	m := &Matcher{
		idToRow:    make(map[int]int),
		iconGroups: make(map[int][]int),
		errors:     make(map[int]string),
		crops:      len(imgutil.Crops),
		featureDim: imgutil.FeatureDim,
	}
	ids := make([]int, 0, len(images))
	for id := range images {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	m.ids = make([]int, 0, len(images))
	m.colour = make([]float32, 0, len(images)*len(imgutil.Crops)*imgutil.FeatureDim)
	m.hash = make([]int8, 0, len(images)*63)
	m.hashCrops = make([]int8, 0, len(images)*len(imgutil.Crops)*63)

	type fingerprintResult struct {
		fp  *imgutil.StoredFingerprint
		err string
	}
	results := make([]fingerprintResult, len(ids))
	workers := runtime.GOMAXPROCS(0)
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}
	// Decoding and resizing remain the expensive part of index construction;
	// fan the work out while preserving deterministic id ordering afterwards.
	jobs := make(chan int)
	var wait sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range jobs {
				id := ids[index]
				raw, err := load(images[id])
				if err != nil {
					results[index].err = fmt.Sprintf("read: %v", err)
					continue
				}
				img, err := imgutil.DecodeBytes(raw)
				if err != nil {
					results[index].err = err.Error()
					continue
				}
				results[index].fp = imgutil.StoredFingerprintOf(img)
			}
		}()
	}
	for index := range ids {
		jobs <- index
	}
	close(jobs)
	wait.Wait()

	contentGroups := make(map[string][]int)
	for index, id := range ids {
		result := results[index]
		if result.fp == nil {
			m.errors[id] = result.err
			continue
		}
		fp := result.fp
		m.ids = append(m.ids, id)
		m.idToRow[id] = len(m.ids) - 1
		m.colour = append(m.colour, fp.Colour...)
		m.hash = append(m.hash, fp.Hash...)
		m.hashCrops = append(m.hashCrops, fp.CropHashes...)
		contentGroups[fp.ContentHash] = append(contentGroups[fp.ContentHash], id)
	}
	for _, members := range contentGroups {
		if len(members) <= 1 {
			continue
		}
		sort.Ints(members)
		for _, id := range members {
			m.iconGroups[id] = members
		}
		group := append([]int(nil), members...)
		m.dupGroups = append(m.dupGroups, group)
	}
	sort.Slice(m.dupGroups, func(i, j int) bool {
		if len(m.dupGroups[i]) == 0 {
			return false
		}
		if len(m.dupGroups[j]) == 0 {
			return true
		}
		return m.dupGroups[i][0] < m.dupGroups[j][0]
	})
	m.buildSecs = time.Since(started).Seconds()
	if logf != nil {
		extra := ""
		if len(m.errors) > 0 {
			extra = fmt.Sprintf(", %d failed", len(m.errors))
		}
		logf(fmt.Sprintf("image index: %d icons in %.2fs%s", len(m.ids), m.buildSecs, extra))
	}
	return m
}

// Len returns the number of indexed icons.
func (m *Matcher) Len() int { return len(m.ids) }

// IDs returns the indexed monster ids.
func (m *Matcher) IDs() []int { return m.ids }

// IDToRow maps a monster id to its index row.
func (m *Matcher) IDToRow(id int) (int, bool) {
	row, ok := m.idToRow[id]
	return row, ok
}

// Errors returns a copy of per-icon decode errors.
func (m *Matcher) Errors() map[int]string {
	out := make(map[int]string, len(m.errors))
	for k, v := range m.errors {
		out[k] = v
	}
	return out
}

// DuplicateGroupCount returns the number of byte-identical icon groups.
func (m *Matcher) DuplicateGroupCount() int { return len(m.dupGroups) }

// BuildSeconds returns how long index construction took.
func (m *Matcher) BuildSeconds() float64 { return m.buildSecs }

// Search ranks every stored icon against the query image.
//
// allowed, when non-nil, restricts ranking to a subset of ids (used for the
// element-first card flow).
func (m *Matcher) Search(img image.Image, topK int, allowed map[int]bool) *MatchResult {
	if len(m.ids) == 0 {
		return &MatchResult{}
	}
	started := time.Now()
	tile, metrics := imgutil.DetectMonsterTile(img)
	query := imgutil.QueryFingerprintOf(img)
	n := len(m.ids)
	k := query.Crops
	crops := m.crops

	// allowedMask is nil when every icon is allowed.
	var allowedMask []bool
	if allowed != nil {
		mask := make([]bool, n)
		count := 0
		for id := range allowed {
			if row, ok := m.idToRow[id]; ok {
				if !mask[row] {
					mask[row] = true
					count++
				}
			}
		}
		if count > 0 {
			allowedMask = mask
		}
	}

	colourScores := make([]float64, n)
	verifyScores := make([]float64, n)
	hashScores := make([]float64, n)
	scores := make([]float64, n)
	dim := m.featureDim
	for row := 0; row < n; row++ {
		rowBase := row * crops * dim
		bestColour := math.Inf(-1)
		for c := 0; c < crops; c++ {
			stored := m.colour[rowBase+c*dim : rowBase+(c+1)*dim]
			for qc := 0; qc < k; qc++ {
				q := query.Colour[qc*dim : (qc+1)*dim]
				var dot float64
				for i := 0; i < dim; i++ {
					dot += float64(stored[i]) * float64(q[i])
				}
				if dot > bestColour {
					bestColour = dot
				}
			}
		}
		colourScores[row] = bestColour / float64(dim)

		var hashDot int
		hashStart := row * 63
		for i := 0; i < 63; i++ {
			hashDot += int(m.hash[hashStart+i]) * int(query.Hash[i])
		}
		hashScores[row] = float64(hashDot) / 63.0

		bestVerify := math.Inf(-1)
		for c := 0; c < crops; c++ {
			stored := m.hashCrops[(row*crops+c)*63 : (row*crops+c+1)*63]
			for qc := 0; qc < k; qc++ {
				q := query.CropHashes[qc*63 : (qc+1)*63]
				var dot int
				for i := 0; i < 63; i++ {
					dot += int(stored[i]) * int(q[i])
				}
				v := float64(dot) / 63.0
				if v > bestVerify {
					bestVerify = v
				}
			}
		}
		verifyScores[row] = bestVerify
		scores[row] = colourScores[row] + imgutil.HashWeight*hashScores[row]
	}

	order := make([]int, 0, n)
	bestScore := math.Inf(-1)
	bestID := 0
	for row := 0; row < n; row++ {
		if allowedMask != nil && !allowedMask[row] {
			scores[row] = math.Inf(-1)
			continue
		}
		order = append(order, row)
		if scores[row] > bestScore {
			bestScore = scores[row]
			bestID = m.ids[row]
		}
	}
	if len(order) == 0 {
		return &MatchResult{Tile: tile, TileMetrics: metrics}
	}
	sort.Slice(order, func(i, j int) bool {
		ri, rj := order[i], order[j]
		if scores[ri] != scores[rj] {
			return scores[ri] > scores[rj]
		}
		return m.ids[ri] < m.ids[rj]
	})

	tieIDs := make(map[int]bool)
	if group, ok := m.iconGroups[bestID]; ok {
		for _, id := range group {
			tieIDs[id] = true
		}
	}
	tieIDs[bestID] = true
	for _, row := range order {
		if scores[row] >= bestScore-1e-6 {
			tieIDs[m.ids[row]] = true
		}
	}

	candidates := make([]Candidate, 0, topK+len(tieIDs))
	seen := make(map[int]bool, topK+len(tieIDs))
	allTiesSeen := func() bool {
		for id := range tieIDs {
			if !seen[id] {
				return false
			}
		}
		return true
	}
	for _, row := range order {
		mid := m.ids[row]
		if seen[mid] {
			continue
		}
		if len(candidates) >= topK && allTiesSeen() {
			break
		}
		if len(candidates) >= topK && !tieIDs[mid] {
			continue
		}
		seen[mid] = true
		same := false
		if group, ok := m.iconGroups[bestID]; ok {
			for _, id := range group {
				if id == mid {
					same = true
					break
				}
			}
		}
		candidates = append(candidates, Candidate{
			MonsterID:       mid,
			Score:           scores[row],
			ColourScore:     colourScores[row],
			HashScore:       hashScores[row],
			VerifyHashScore: verifyScores[row],
			Rank:            len(candidates) + 1,
			SameIcon:        same,
		})
	}

	tieList := make([]int, 0, len(tieIDs))
	for id := range tieIDs {
		tieList = append(tieList, id)
	}
	sort.Ints(tieList)
	for _, mid := range tieList {
		if seen[mid] {
			continue
		}
		row := m.idToRow[mid]
		seen[mid] = true
		candidates = append(candidates, Candidate{
			MonsterID:       mid,
			Score:           scores[row],
			ColourScore:     colourScores[row],
			HashScore:       hashScores[row],
			VerifyHashScore: verifyScores[row],
			Rank:            len(candidates) + 1,
			SameIcon:        true,
		})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].MonsterID < candidates[j].MonsterID
	})
	for i := range candidates {
		candidates[i].Rank = i + 1
	}

	topIDs := make([]int, 0, len(tieIDs))
	for _, c := range candidates {
		if tieIDs[c.MonsterID] {
			topIDs = append(topIDs, c.MonsterID)
		}
	}
	maxOutside := math.Inf(-1)
	hasOutside := false
	for row := 0; row < n; row++ {
		if math.IsInf(scores[row], -1) {
			continue
		}
		if tieIDs[m.ids[row]] {
			continue
		}
		if scores[row] > maxOutside {
			maxOutside = scores[row]
		}
		hasOutside = true
	}
	margin := 0.0
	if hasOutside {
		margin = bestScore - maxOutside
	}
	return &MatchResult{
		Candidates:  candidates,
		Ambiguous:   len(topIDs) > 1,
		TopIDs:      topIDs,
		Margin:      margin,
		ElapsedMS:   float64(time.Since(started).Microseconds()) / 1000.0,
		Tile:        tile,
		TileMetrics: metrics,
	}
}
