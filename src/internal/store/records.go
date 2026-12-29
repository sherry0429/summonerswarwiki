package store

import (
	"encoding/base64"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

func normalizeNameValue(value *string) string {
	if value == nil {
		return ""
	}
	return normalizeNameString(*value)
}

func normalizeNameString(value string) string {
	return strings.Join(strings.Fields(strings.ToLower(value)), " ")
}

func looseNameString(value string) string {
	var b strings.Builder
	for _, r := range normalizeNameString(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Store) metaLocked(id int) *Meta {
	if s.metas == nil {
		return nil
	}
	return s.metas[id]
}

func (s *Store) displayNameLocked(id int) string {
	id = s.canonicalIDLocked(id)
	return monsterDisplayName(s.metaLocked(id), id)
}

// isStylizedMonsterName reports names such as "7R1X" or "51LV3R" that read
// like a code rather than a name.  The catalogue keeps the official awakened
// name in the database, but the UI falls back to the base family name.
func isStylizedMonsterName(name string) bool {
	if name == "" {
		return false
	}
	hasDigit := false
	for _, r := range name {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z'):
		default:
			return false
		}
	}
	return hasDigit
}

func monsterDisplayName(meta *Meta, id int) string {
	if meta != nil && meta.Name != nil && *meta.Name != "" {
		name := *meta.Name
		if meta.FamilyName != nil && isStylizedMonsterName(name) {
			if family := strings.TrimSpace(*meta.FamilyName); family != "" {
				return family
			}
		}
		return name
	}
	return "Monster #" + strconv.Itoa(id)
}

func (s *Store) pickSortKey(id int) (float64, int) {
	rate := 0.0
	if st := s.stats[id]; st != nil && st.PickRate != nil {
		rate = *st.PickRate
	}
	return -rate, id
}

func (s *Store) uniqueSortedByPick(ids []int) []int {
	seen := make(map[int]bool, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, idi := s.pickSortKey(out[i])
		rj, idj := s.pickSortKey(out[j])
		if ri != rj {
			return ri < rj
		}
		return idi < idj
	})
	return out
}

func (s *Store) imageURLLocked(id int) string {
	if asset, ok := s.images[id]; ok {
		return s.urlPrefix + "/images/" + url.PathEscape(asset.Name)
	}
	return s.urlPrefix + "/static/placeholder.svg"
}

func mimeForSuffix(suffix string) string {
	switch strings.ToLower(suffix) {
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".svg":
		return "image/svg+xml"
	default:
		return "application/octet-stream"
	}
}

func (s *Store) imageObjectLocked(id int, embed bool) map[string]any {
	asset, ok := s.images[id]
	if !ok {
		var b64 any
		if embed {
			b64 = s.placeholderURL
		}
		return map[string]any{
			"available": false,
			"filename":  nil,
			"url":       s.urlPrefix + "/static/placeholder.svg",
			"base64":    b64,
		}
	}
	var b64 any
	if embed {
		stored, found, err := s.ReadAsset(asset.Name)
		if err != nil || !found {
			b64 = s.placeholderURL
		} else {
			mime := asset.Mime
			if mime == "" {
				mime = mimeForSuffix(filepath.Ext(asset.Name))
			}
			b64 = "data:" + mime + ";base64," +
				base64.StdEncoding.EncodeToString(stored.Data)
		}
	}
	return map[string]any{
		"available": true,
		"filename":  asset.Name,
		"url":       s.urlPrefix + "/images/" + url.PathEscape(asset.Name),
		"base64":    b64,
	}
}

func (s *Store) statsOutLocked(id int) any {
	st := s.stats[id]
	if st == nil {
		return nil
	}
	return map[string]any{
		"pick_rate":  st.PickRate,
		"win_rate":   st.WinRate,
		"ban_rate":   st.BanRate,
		"lead_rate":  st.LeadRate,
		"pick_count": st.PickCount,
		"win_count":  st.WinCount,
		"ban_count":  st.BanCount,
		"lead_count": st.LeadCount,
	}
}

func (s *Store) tagObjectsLocked(meta *Meta) []any {
	out := make([]any, 0)
	if meta == nil {
		return out
	}
	for _, key := range meta.Tags {
		label, ok := s.tagLabels[key]
		if !ok {
			continue
		}
		out = append(out, map[string]any{"key": key, "label": label})
	}
	return out
}

func (s *Store) communitySummaryLocked(meta *Meta) []any {
	if meta == nil || len(meta.CommunitySummaries) == 0 {
		return []any{}
	}
	out := make([]any, 0, len(meta.CommunitySummaries))
	for _, summary := range meta.CommunitySummaries {
		var runeSet any
		if summary.TopRuneSet != nil {
			runeSet = *summary.TopRuneSet
		}
		out = append(out, map[string]any{
			"top_rune_set":          runeSet,
			"total_builds_analyzed": summary.TotalBuildsAnalyzed,
		})
	}
	return out
}

func (s *Store) nightmarePicksLocked(id int, embedOpponents bool, limit int) []any {
	entries := s.loadNightmare(id)
	type pick struct {
		entry NightmareEntry
		rank  int
	}
	picks := make([]pick, 0, len(entries))
	for _, entry := range entries {
		picks = append(picks, pick{entry: entry})
	}
	sort.SliceStable(picks, func(i, j int) bool {
		pi := intValue(picks[i].entry.PickTotal)
		pj := intValue(picks[j].entry.PickTotal)
		if pi != pj {
			return pi > pj
		}
		wi := intValue(picks[i].entry.WinTotal)
		wj := intValue(picks[j].entry.WinTotal)
		return wi > wj
	})
	for i := range picks {
		picks[i].rank = i + 1
	}
	if limit > 0 && len(picks) > limit {
		picks = picks[:limit]
	}
	out := make([]any, 0, len(picks))
	for _, p := range picks {
		out = append(out, map[string]any{
			"opponent1_monster_id": p.entry.Opponent1,
			"opponent2_monster_id": p.entry.Opponent2,
			"opponent1":            s.miniMonsterLocked(p.entry.Opponent1, embedOpponents),
			"opponent2":            s.miniMonsterLocked(p.entry.Opponent2, embedOpponents),
			"win_rate":             p.entry.WinRate,
			"win_total":            p.entry.WinTotal,
			"pick_total":           p.entry.PickTotal,
			"rank":                 p.rank,
		})
	}
	return out
}

func (s *Store) miniMonsterLocked(id int, embed bool) map[string]any {
	id = s.canonicalIDLocked(id)
	meta := s.metaLocked(id)
	var name any
	display := "Monster #" + strconv.Itoa(id)
	if meta != nil && meta.Name != nil {
		if *meta.Name != "" {
			name = *meta.Name
			display = monsterDisplayName(meta, id)
		}
	}
	var element any
	if meta != nil {
		element = elementName(meta.Element)
	}
	var family any
	if meta != nil && meta.FamilyName != nil {
		family = *meta.FamilyName
	}
	var pickRate any
	if st := s.stats[id]; st != nil && st.PickRate != nil {
		pickRate = *st.PickRate
	}
	image := s.imageObjectLocked(id, embed)
	_, available := s.images[id]
	return map[string]any{
		"monster_id":      id,
		"id":              id,
		"name":            name,
		"display_name":    display,
		"element":         element,
		"family_name":     family,
		"pick_rate":       pickRate,
		"image":           image,
		"image_base64":    image["base64"],
		"image_url":       s.imageURLLocked(id),
		"image_available": available,
	}
}

func (s *Store) buildRecordLocked(id int, embed string, nightmareLimit int) map[string]any {
	id = s.canonicalIDLocked(id)
	meta := s.metaLocked(id)
	st := s.stats[id]
	embedPrimary := embed == "primary" || embed == "all"
	embedOpponents := embed == "all"

	var name any
	display := "Monster #" + strconv.Itoa(id)
	if meta != nil && meta.Name != nil {
		if *meta.Name != "" {
			name = *meta.Name
			display = monsterDisplayName(meta, id)
		}
	}

	var element any
	if meta != nil {
		element = elementName(meta.Element)
	}
	image := s.imageObjectLocked(id, embedPrimary)
	entries := s.loadNightmare(id)
	total := 0
	for _, e := range entries {
		if e.Opponent1 >= 0 && e.Opponent2 >= 0 {
			total++
		}
	}
	picks := s.nightmarePicksLocked(id, embedOpponents, nightmareLimit)
	_, available := s.images[id]
	record := map[string]any{
		"monster_id":             id,
		"id":                     id,
		"name":                   name,
		"display_name":           display,
		"element":                element,
		"family_name":            nil,
		"family_id":              nil,
		"natural_stars":          nil,
		"image_filename":         nil,
		"base_hp":                nil,
		"base_attack":            nil,
		"base_defense":           nil,
		"base_speed":             nil,
		"crit_rate":              nil,
		"tags":                   s.tagObjectsLocked(meta),
		"leader_skill_attribute": nil,
		"leader_skill_amount":    nil,
		"leader_skill_area":      nil,
		"leader_skill": map[string]any{
			"attribute": nil,
			"amount":    nil,
			"area":      nil,
		},
		"monster_community_summary": s.communitySummaryLocked(meta),
		"pick_rate":                 nil,
		"win_rate":                  nil,
		"ban_rate":                  nil,
		"lead_rate":                 nil,
		"pick_count":                nil,
		"win_count":                 nil,
		"ban_count":                 nil,
		"lead_count":                nil,
		"stats":                     s.statsOutLocked(id),
		"has_stats":                 st != nil,
		"image":                     image,
		"image_base64":              image["base64"],
		"image_url":                 s.imageURLLocked(id),
		"image_available":           available,
		"nightmare_picks":           picks,
		"nightmare_available":       total > 0,
		"nightmare_total":           total,
		"nightmare_returned":        len(picks),
	}
	if meta != nil {
		record["family_name"] = meta.FamilyName
		record["family_id"] = meta.FamilyID
		record["natural_stars"] = meta.NaturalStars
		record["image_filename"] = meta.ImageFilename
		record["base_hp"] = meta.BaseHP
		record["base_attack"] = meta.BaseAttack
		record["base_defense"] = meta.BaseDefense
		record["base_speed"] = meta.BaseSpeed
		record["crit_rate"] = meta.CritRate
		record["leader_skill_attribute"] = meta.LeaderSkillAttribute
		record["leader_skill_amount"] = meta.LeaderSkillAmount
		record["leader_skill_area"] = meta.LeaderSkillArea
		record["leader_skill"] = map[string]any{
			"attribute": meta.LeaderSkillAttribute,
			"amount":    meta.LeaderSkillAmount,
			"area":      meta.LeaderSkillArea,
		}
	}
	if st != nil {
		record["pick_rate"] = st.PickRate
		record["win_rate"] = st.WinRate
		record["ban_rate"] = st.BanRate
		record["lead_rate"] = st.LeadRate
		record["pick_count"] = st.PickCount
		record["win_count"] = st.WinCount
		record["ban_count"] = st.BanCount
		record["lead_count"] = st.LeadCount
	}
	return record
}

func (s *Store) summaryLocked(id int, embed bool) map[string]any {
	id = s.canonicalIDLocked(id)
	meta := s.metaLocked(id)
	var name any
	display := "Monster #" + strconv.Itoa(id)
	if meta != nil && meta.Name != nil {
		if *meta.Name != "" {
			name = *meta.Name
			display = monsterDisplayName(meta, id)
		}
	}
	var element any
	if meta != nil {
		element = elementName(meta.Element)
	}
	var family any
	if meta != nil && meta.FamilyName != nil {
		family = *meta.FamilyName
	}
	var pickRate any
	st := s.stats[id]
	if st != nil && st.PickRate != nil {
		pickRate = *st.PickRate
	}
	image := s.imageObjectLocked(id, embed)
	_, available := s.images[id]
	return map[string]any{
		"monster_id":      id,
		"name":            name,
		"display_name":    display,
		"element":         element,
		"family_name":     family,
		"pick_rate":       pickRate,
		"image":           image,
		"image_base64":    image["base64"],
		"image_url":       s.imageURLLocked(id),
		"image_available": available,
		"has_stats":       st != nil,
	}
}

func (s *Store) listRecordLocked(id int) map[string]any {
	id = s.canonicalIDLocked(id)
	meta := s.metaLocked(id)
	stats := s.stats[id]
	var name any
	display := "Monster #" + strconv.Itoa(id)
	if meta != nil && meta.Name != nil {
		if *meta.Name != "" {
			name = *meta.Name
			display = monsterDisplayName(meta, id)
		}
	}
	var element any
	if meta != nil {
		element = elementName(meta.Element)
	}
	record := map[string]any{
		"monster_id":      id,
		"id":              id,
		"name":            name,
		"display_name":    display,
		"element":         element,
		"family_name":     nil,
		"natural_stars":   nil,
		"base_hp":         nil,
		"base_attack":     nil,
		"base_defense":    nil,
		"base_speed":      nil,
		"crit_rate":       nil,
		"tags":            s.tagObjectsLocked(meta),
		"pick_rate":       nil,
		"has_stats":       stats != nil,
		"image_url":       s.imageURLLocked(id),
		"image_available": false,
	}
	if meta != nil {
		if meta.FamilyName != nil {
			record["family_name"] = *meta.FamilyName
		}
		record["natural_stars"] = meta.NaturalStars
		record["base_hp"] = meta.BaseHP
		record["base_attack"] = meta.BaseAttack
		record["base_defense"] = meta.BaseDefense
		record["base_speed"] = meta.BaseSpeed
		record["crit_rate"] = meta.CritRate
	}
	if stats != nil && stats.PickRate != nil {
		record["pick_rate"] = *stats.PickRate
	}
	_, record["image_available"] = s.images[id]
	return record
}

func (s *Store) searchNameLocked(query string) ([]int, []int) {
	q := normalizeNameString(query)
	if q == "" {
		return nil, nil
	}
	looseQ := looseNameString(query)
	var exact, prefix, contains, family []int
	for _, entry := range s.nameIndex {
		if entry.Name == q {
			exact = append(exact, entry.ID)
		} else if strings.HasPrefix(entry.Name, q) {
			prefix = append(prefix, entry.ID)
		} else if strings.Contains(entry.Name, q) {
			contains = append(contains, entry.ID)
		}
	}
	for _, entry := range s.familyIndex {
		if entry.Name == q || strings.Contains(entry.Name, q) {
			family = append(family, entry.ID)
		}
	}
	if looseQ != "" && len(exact) == 0 && len(prefix) == 0 && len(contains) == 0 {
		for _, entry := range s.nameIndex {
			loose := looseNameString(entry.Name)
			if loose == looseQ {
				exact = append(exact, entry.ID)
			} else if strings.HasPrefix(loose, looseQ) {
				prefix = append(prefix, entry.ID)
			} else if strings.Contains(loose, looseQ) {
				contains = append(contains, entry.ID)
			}
		}
	}

	chosen := make([]int, 0, 20)
	seen := make(map[int]bool)
	buckets := [][]int{exact, prefix, contains, family}
	for _, bucket := range buckets {
		sorted := s.uniqueSortedByPick(bucket)
		for _, id := range sorted {
			if seen[id] {
				continue
			}
			seen[id] = true
			chosen = append(chosen, id)
			if len(chosen) >= 20 {
				break
			}
		}
		if len(chosen) >= 20 {
			break
		}
	}

	var suggestions []int
	if len(chosen) == 0 {
		names := make([]string, 0, len(s.nameIndex))
		for _, entry := range s.nameIndex {
			names = append(names, entry.Name)
		}
		closeNames := closeMatches(q, names, 8, 0.55)
		seenSuggestions := make(map[int]bool)
		for _, name := range closeNames {
			for _, entry := range s.nameIndex {
				if entry.Name != name || seenSuggestions[entry.ID] {
					continue
				}
				seenSuggestions[entry.ID] = true
				suggestions = append(suggestions, entry.ID)
				if len(suggestions) >= 8 {
					break
				}
			}
			if len(suggestions) >= 8 {
				break
			}
		}
		suggestions = s.uniqueSortedByPick(suggestions)
		if len(suggestions) > 8 {
			suggestions = suggestions[:8]
		}
	}
	return chosen, suggestions
}

type closeMatch struct {
	score float64
	name  string
}

func closeMatches(word string, possibilities []string, n int, cutoff float64) []string {
	results := make([]closeMatch, 0, len(possibilities))
	for _, candidate := range possibilities {
		score := lcsRatio(word, candidate)
		if score >= cutoff {
			results = append(results, closeMatch{score: score, name: candidate})
		}
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].name > results[j].name
	})
	if len(results) > n {
		results = results[:n]
	}
	out := make([]string, len(results))
	for i, item := range results {
		out[i] = item.name
	}
	return out
}

func lcsRatio(a, b string) float64 {
	ar, br := []rune(a), []rune(b)
	if len(ar)+len(br) == 0 {
		return 1
	}
	prev := make([]int, len(br)+1)
	curr := make([]int, len(br)+1)
	for i := 1; i <= len(ar); i++ {
		for j := 1; j <= len(br); j++ {
			if ar[i-1] == br[j-1] {
				curr[j] = prev[j-1] + 1
			} else if prev[j] > curr[j-1] {
				curr[j] = prev[j]
			} else {
				curr[j] = curr[j-1]
			}
		}
		prev, curr = curr, prev
	}
	lcs := prev[len(br)]
	return 2 * float64(lcs) / float64(len(ar)+len(br))
}

func intOrNilFromString(value string) *int {
	text := strings.TrimSpace(value)
	if text == "" {
		return nil
	}
	number, err := strconv.Atoi(text)
	if err != nil {
		return nil
	}
	return &number
}
