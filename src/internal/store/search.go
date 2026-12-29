package store

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sherry0429/summonerswarwiki/src/internal/imgutil"
	"github.com/sherry0429/summonerswarwiki/src/internal/matcher"
)

// SearchRequest contains the parsed query parameters for /api/search.
type SearchRequest struct {
	ImageBase64    *string
	RawImage       []byte
	MonsterID      *string
	Name           *string
	Embed          string
	TopK           int
	NightmareLimit int
}

// Search performs an image, id or name search.
func (s *Store) Search(req SearchRequest) (int, map[string]any, error) {
	started := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureFreshLocked(); err != nil {
		return 0, nil, err
	}
	status, payload := s.searchLocked(req, started)
	return status, payload, nil
}

func (s *Store) searchLocked(req SearchRequest, started time.Time) (int, map[string]any) {
	embed := req.Embed
	if embed == "" {
		embed = "all"
	} else if embed != "all" && embed != "primary" && embed != "none" {
		embed = "primary"
	}
	elapsedMS := func() float64 {
		return roundTo(time.Since(started).Seconds()*1000, 2)
	}

	hasImage := (req.ImageBase64 != nil && *req.ImageBase64 != "") || len(req.RawImage) > 0
	if hasImage {
		var (
			im  image.Image
			err error
		)
		if req.ImageBase64 != nil && *req.ImageBase64 != "" {
			im, err = imgutil.DecodeBase64(*req.ImageBase64)
		} else {
			im, err = imgutil.DecodeBytes(req.RawImage)
		}
		if err != nil {
			return 400, map[string]any{
				"matched": false,
				"error":   err.Error(),
				"query":   map[string]any{"type": "image"},
			}
		}
		topK := req.TopK
		if topK < 1 {
			topK = 1
		}
		if topK > 20 {
			topK = 20
		}

		result := &matcher.MatchResult{}
		if s.matcher != nil {
			var allowed map[int]bool
			tile, metrics := imgutil.DetectMonsterTile(im)
			if tile && metrics.ElementHint != "" {
				if group := s.elementIDs[metrics.ElementHint]; len(group) > 0 {
					allowed = group
				}
			}
			result = s.matcher.Search(im, topK, allowed)
		}
		candidates := append([]matcher.Candidate(nil), result.Candidates...)
		if len(candidates) == 0 {
			return 200, map[string]any{
				"matched":    false,
				"match_type": "image",
				"error":      "没有可用的图标索引",
				"query":      map[string]any{"type": "image"},
				"monsters":   []any{},
				"candidates": []any{},
				"notes":      []string{"没有可用的图标索引；请确认 images/ 目录中存在图标文件"},
			}
		}
		candidates = s.canonicalCandidatesLocked(candidates)
		sortCandidates(s, candidates)
		var topGroup []matcher.Candidate
		for _, cand := range candidates {
			if cand.SameIcon {
				topGroup = append(topGroup, cand)
			}
		}
		primary := candidates[0]
		if len(topGroup) > 0 {
			primary = topGroup[0]
		}
		primaryID := primary.MonsterID
		best := candidates[0]
		verified := result.Verified()
		matched := verified
		if meta := s.metaLocked(primaryID); meta == nil || meta.Name == nil || *meta.Name == "" {
			matched = false
		}

		candidateList := make([]any, 0, len(candidates))
		for rank, cand := range candidates {
			item := s.summaryLocked(cand.MonsterID, embed == "all")
			item["score"] = roundTo(cand.Score, 6)
			item["colour_score"] = roundTo(cand.ColourScore, 6)
			item["hash_score"] = roundTo(cand.HashScore, 6)
			item["verify_hash_score"] = roundTo(cand.VerifyHashScore, 6)
			item["rank"] = rank + 1
			item["same_icon"] = cand.SameIcon
			candidateList = append(candidateList, item)
		}

		notes := []string{}
		if result.Ambiguous {
			names := make([]string, 0, len(result.TopIDs))
			seenNames := make(map[int]bool, len(result.TopIDs))
			for _, id := range result.TopIDs {
				id = s.canonicalIDLocked(id)
				if seenNames[id] {
					continue
				}
				seenNames[id] = true
				names = append(names, s.displayNameLocked(id))
			}
			notes = append(notes, fmt.Sprintf("%d 个魔灵使用相同图标：%s",
				len(names), strings.Join(names, "、")))
		}
		if !verified {
			notes = append(notes, "未通过图标结构校验，可能不是目标魔灵图标；以下仅为相似度最高的候选")
		} else if !matched {
			notes = append(notes, "匹配到候选，但缺少魔灵名称元数据")
		}

		primaryRecord := s.buildRecordLocked(primaryID, embed, req.NightmareLimit)
		bounds := im.Bounds()
		confidence := math.Min(99.9, math.Max(0.0, best.ColourScore*100))
		payload := map[string]any{
			"matched":             matched,
			"match_type":          "image",
			"monster":             primaryRecord,
			"image_url":           primaryRecord["image_url"],
			"image_base64":        primaryRecord["image_base64"],
			"nightmare_picks":     primaryRecord["nightmare_picks"],
			"nightmare_available": primaryRecord["nightmare_available"],
			"nightmare_total":     primaryRecord["nightmare_total"],
			"nightmare_returned":  primaryRecord["nightmare_returned"],
			"nightmare_limit":     req.NightmareLimit,
			"confidence":          roundTo(confidence, 1),
			"score":               roundTo(best.Score, 6),
			"verify_hash_score":   roundTo(best.VerifyHashScore, 6),
			"verified":            verified,
			"margin":              roundTo(result.Margin, 6),
			"query": map[string]any{
				"type":   "image",
				"width":  bounds.Dx(),
				"height": bounds.Dy(),
			},
			"monsters":    []any{primaryRecord},
			"candidates":  candidateList,
			"suggestions": []any{},
			"notes":       notes,
			"elapsed_ms":  elapsedMS(),
			"index":       s.statusLocked(),
		}
		return 200, payload
	}

	if req.MonsterID != nil && strings.TrimSpace(*req.MonsterID) != "" {
		raw := *req.MonsterID
		text := strings.TrimLeft(strings.TrimSpace(raw), "#")
		mid, err := strconv.Atoi(text)
		if err != nil {
			return 400, map[string]any{
				"matched": false,
				"error":   "monster_id 必须是整数",
				"query":   map[string]any{"type": "id", "value": raw},
			}
		}
		mid = s.canonicalIDLocked(mid)
		if _, ok := s.metas[mid]; !ok {
			return 200, map[string]any{
				"matched":      false,
				"match_type":   "id",
				"monster":      nil,
				"image_url":    nil,
				"image_base64": nil,
				"query":        map[string]any{"type": "id", "value": mid},
				"monsters":     []any{},
				"candidates":   []any{},
				"suggestions":  []any{},
				"notes":        []string{fmt.Sprintf("未找到 monster_id=%d", mid)},
				"elapsed_ms":   elapsedMS(),
			}
		}
		record := s.buildRecordLocked(mid, embed, req.NightmareLimit)
		payload := map[string]any{
			"matched":             true,
			"match_type":          "id",
			"monster":             record,
			"image_url":           record["image_url"],
			"image_base64":        record["image_base64"],
			"nightmare_picks":     record["nightmare_picks"],
			"nightmare_available": record["nightmare_available"],
			"nightmare_total":     record["nightmare_total"],
			"nightmare_returned":  record["nightmare_returned"],
			"nightmare_limit":     req.NightmareLimit,
			"confidence":          nil,
			"score":               nil,
			"margin":              nil,
			"query":               map[string]any{"type": "id", "value": mid},
			"monsters":            []any{record},
			"candidates":          []any{s.summaryLocked(mid, embed == "all")},
			"suggestions":         []any{},
			"notes":               []string{},
			"elapsed_ms":          elapsedMS(),
			"index":               s.statusLocked(),
		}
		return 200, payload
	}

	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		name := strings.TrimSpace(*req.Name)
		matches, suggestions := s.searchNameLocked(name)
		if len(matches) > 0 {
			records := make([]any, 0, len(matches))
			for _, id := range matches {
				records = append(records, s.buildRecordLocked(id, embed, req.NightmareLimit))
			}
			candidateList := make([]any, 0, len(matches))
			for _, id := range matches {
				candidateList = append(candidateList, s.summaryLocked(id, embed == "all"))
			}
			first := records[0].(map[string]any)
			return 200, map[string]any{
				"matched":      true,
				"match_type":   "name",
				"monster":      first,
				"image_url":    first["image_url"],
				"image_base64": first["image_base64"],
				"confidence":   nil,
				"score":        nil,
				"margin":       nil,
				"query":        map[string]any{"type": "name", "value": name},
				"monsters":     records,
				"candidates":   candidateList,
				"suggestions":  []any{},
				"notes":        []string{},
				"elapsed_ms":   elapsedMS(),
				"index":        s.statusLocked(),
			}
		}
		candidates := make([]any, 0, len(suggestions))
		for _, id := range suggestions {
			candidates = append(candidates, s.summaryLocked(id, embed == "all"))
		}
		notes := []string{"未找到完全匹配的魔灵"}
		if len(suggestions) > 0 {
			notes = append(notes, "以下为名称相近的建议")
		}
		return 200, map[string]any{
			"matched":      false,
			"match_type":   "name",
			"monster":      nil,
			"image_url":    nil,
			"image_base64": nil,
			"query":        map[string]any{"type": "name", "value": name},
			"monsters":     []any{},
			"candidates":   candidates,
			"suggestions":  candidates,
			"notes":        notes,
			"elapsed_ms":   elapsedMS(),
			"index":        s.statusLocked(),
		}
	}

	return 400, map[string]any{
		"matched": false,
		"error":   "请提供 name、monster_id 或 image_base64 之一",
	}
}

func sortCandidates(s *Store, candidates []matcher.Candidate) {
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		ri, idi := s.pickSortKey(a.MonsterID)
		rj, idj := s.pickSortKey(b.MonsterID)
		if ri != rj {
			return ri < rj
		}
		return idi < idj
	})
}

// canonicalCandidatesLocked merges pre-awakening matches into their awakened
// profile so the public API never shows two entries for the same character.
func (s *Store) canonicalCandidatesLocked(candidates []matcher.Candidate) []matcher.Candidate {
	seen := make(map[int]int, len(candidates))
	out := make([]matcher.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		candidate.MonsterID = s.canonicalIDLocked(candidate.MonsterID)
		if index, ok := seen[candidate.MonsterID]; ok {
			if candidate.Score > out[index].Score {
				out[index] = candidate
			}
			continue
		}
		seen[candidate.MonsterID] = len(out)
		out = append(out, candidate)
	}
	return out
}

// ListOptions contains the parsed filters for /api/monsters.
type ListOptions struct {
	Elements []string
	Stars    []string
	Tags     []string
	Query    *string
	Sort     string
	Order    string
	Limit    *int
	Offset   int
}

// List returns a filtered, sorted, paginated monster catalogue.
func (s *Store) List(opts ListOptions) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureFreshLocked(); err != nil {
		return nil, err
	}
	return s.listLocked(opts), nil
}

func (s *Store) listLocked(opts ListOptions) map[string]any {
	allowedElements := make(map[string]bool)
	for _, element := range opts.Elements {
		value := element
		normalized := elementName(&value)
		if normalized != nil && *normalized != "" {
			allowedElements[strings.ToLower(*normalized)] = true
		}
	}
	allowedStars := make(map[int]bool)
	for _, value := range opts.Stars {
		if number := intOrNilFromString(value); number != nil {
			allowedStars[*number] = true
		}
	}
	aliases := make(map[string]string, len(s.tagLabels)*2)
	for key, label := range s.tagLabels {
		aliases[label] = key
		aliases[key] = key
	}
	allowedTags := make(map[string]bool)
	for _, value := range opts.Tags {
		if key, ok := aliases[strings.TrimSpace(value)]; ok {
			allowedTags[key] = true
		}
	}
	q := normalizeNameValue(opts.Query)

	matched := make([]int, 0, len(s.metas))
	for _, id := range s.metaOrder {
		if s.isBaseFormLocked(id) {
			continue
		}
		meta := s.metas[id]
		if meta == nil {
			continue
		}
		var element string
		if normalized := elementName(meta.Element); normalized != nil {
			element = strings.ToLower(*normalized)
		}
		if len(allowedElements) > 0 && !allowedElements[element] {
			continue
		}
		if len(allowedStars) > 0 {
			if meta.NaturalStars == nil || !allowedStars[*meta.NaturalStars] {
				continue
			}
		}
		if len(allowedTags) > 0 {
			found := false
			for _, key := range meta.Tags {
				if allowedTags[key] {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if q != "" {
			name := normalizeNameValue(meta.Name)
			family := normalizeNameValue(meta.FamilyName)
			tagTerms := make([]string, 0, len(meta.Tags)*2)
			for _, key := range meta.Tags {
				if label, ok := s.tagLabels[key]; ok {
					tagTerms = append(tagTerms, normalizeNameString(label))
				}
				tagTerms = append(tagTerms, normalizeNameString(key))
			}
			found := strings.Contains(name, q) || strings.Contains(family, q)
			if !found {
				for _, term := range tagTerms {
					if strings.Contains(term, q) {
						found = true
						break
					}
				}
			}
			if !found {
				continue
			}
		}
		matched = append(matched, id)
	}

	sortKey, ok := listSortFields[strings.ToLower(strings.TrimSpace(opts.Sort))]
	if !ok {
		sortKey = "natural_stars"
	}
	descending := strings.ToLower(strings.TrimSpace(opts.Order)) != "asc"
	nameOf := func(id int) string {
		meta := s.metas[id]
		if meta == nil {
			return ""
		}
		return normalizeNameValue(meta.Name)
	}
	switch sortKey {
	case "name":
		sort.Slice(matched, func(i, j int) bool {
			a, b := matched[i], matched[j]
			if nameOf(a) != nameOf(b) {
				if descending {
					return nameOf(a) > nameOf(b)
				}
				return nameOf(a) < nameOf(b)
			}
			if descending {
				return a > b
			}
			return a < b
		})
	case "id":
		sort.Slice(matched, func(i, j int) bool {
			if descending {
				return matched[i] > matched[j]
			}
			return matched[i] < matched[j]
		})
	default:
		sort.Slice(matched, func(i, j int) bool {
			a, b := matched[i], matched[j]
			va := metaSortValue(s.metas[a], sortKey)
			vb := metaSortValue(s.metas[b], sortKey)
			if (va == nil) != (vb == nil) {
				return va != nil
			}
			if va != nil && vb != nil && *va != *vb {
				if descending {
					return *va > *vb
				}
				return *va < *vb
			}
			na, nb := nameOf(a), nameOf(b)
			if na != nb {
				return na < nb
			}
			return a < b
		})
	}

	total := len(matched)
	start := opts.Offset
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	var selected []int
	if opts.Limit == nil {
		selected = matched[start:]
	} else {
		limit := *opts.Limit
		if limit < 0 {
			limit = 0
		}
		end := start + limit
		if end > total {
			end = total
		}
		selected = matched[start:end]
	}
	records := make([]any, 0, len(selected))
	for _, id := range selected {
		records = append(records, s.listRecordLocked(id))
	}
	elementsOut := opts.Elements
	if elementsOut == nil {
		elementsOut = []string{}
	}
	starsOut := opts.Stars
	if starsOut == nil {
		starsOut = []string{}
	}
	tagsOut := opts.Tags
	if tagsOut == nil {
		tagsOut = []string{}
	}
	var queryOut any
	if opts.Query != nil {
		queryOut = *opts.Query
	}
	var limitOut any
	if opts.Limit != nil {
		limitOut = *opts.Limit
	}
	orderOut := "desc"
	if !descending {
		orderOut = "asc"
	}
	return map[string]any{
		"ok":     true,
		"total":  total,
		"count":  len(records),
		"offset": opts.Offset,
		"limit":  limitOut,
		"sort":   opts.Sort,
		"order":  orderOut,
		"filters": map[string]any{
			"elements": elementsOut,
			"stars":    starsOut,
			"tags":     tagsOut,
			"query":    queryOut,
		},
		"monsters": records,
		"index":    s.statusLocked(),
	}
}

func metaSortValue(meta *Meta, field string) *int {
	if meta == nil {
		return nil
	}
	switch field {
	case "natural_stars":
		return meta.NaturalStars
	case "base_hp":
		return meta.BaseHP
	case "base_defense":
		return meta.BaseDefense
	case "base_speed":
		return meta.BaseSpeed
	case "base_attack":
		return meta.BaseAttack
	case "crit_rate":
		return meta.CritRate
	default:
		return nil
	}
}
