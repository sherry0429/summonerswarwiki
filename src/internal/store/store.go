// Package store loads the monster catalogue from SQLite and serves name, id,
// list and image searches.
package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sherry0429/summonerswarwiki/src/internal/matcher"
)

const DefaultPlaceholderSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200" viewBox="0 0 200 200"><rect width="200" height="200" rx="24" fill="#161b26"/><circle cx="100" cy="78" r="34" fill="#2b3446"/><path d="M42 182c4-38 27-58 58-58s54 20 58 58z" fill="#2b3446"/></svg>`

// CommunitySummary is one screenshot/community build summary for a monster.
type CommunitySummary struct {
	ID                  int
	TopRuneSet          *string
	TotalBuildsAnalyzed int
	IsPrimary           bool
}

// Meta is one monster profile from the database.
type Meta struct {
	ID                   int
	Name                 *string
	Element              *string
	FamilyName           *string
	FamilyID             *int
	NaturalStars         *int
	ImageFilename        *string
	BaseHP               *int
	BaseAttack           *int
	BaseDefense          *int
	BaseSpeed            *int
	CritRate             *int
	LeaderSkillAttribute *string
	LeaderSkillAmount    *int
	LeaderSkillArea      *string
	CommunitySummaries   []CommunitySummary
	Tags                 []string
}

// Stats are the pick/win/ban/lead statistics for one monster.
type Stats struct {
	PickCount *int
	WinCount  *int
	BanCount  *int
	LeadCount *int
	PickRate  *float64
	WinRate   *float64
	BanRate   *float64
	LeadRate  *float64
}

// NightmareEntry is one opponent duo row.
type NightmareEntry struct {
	Opponent1 int
	Opponent2 int
	WinRate   *float64
	WinTotal  *int
	PickTotal *int
}

// Asset is a stored media asset. The single binary stores icons in SQLite so
// the runtime data file is self-contained and the admin UI can replace them.
type Asset struct {
	ID             int
	MonsterID      int
	Role           string
	Filename       string
	SourceFilename *string
	Mime           string
	Width          *int
	Height         *int
	Size           int64
	SHA256         string
	IsPrimary      bool
	Data           []byte
}

type imageAsset struct {
	Name           string
	SourceFilename *string
	Mime           string
	Width          *int
	Height         *int
	Size           int64
	SHA256         string
}

// Options configures a Store.
type Options struct {
	DB             *sql.DB
	DBPath         string
	DBExternal     bool
	DatabaseName   string
	PlaceholderSVG []byte
	URLPrefix      string
	Logf           func(string)
}

// Store holds the in-memory catalogue, image index and lookup indexes.
type Store struct {
	db             *sql.DB
	dbPath         string
	dbExternal     bool
	databaseName   string
	urlPrefix      string
	logf           func(string)
	placeholderURL string

	mu             sync.Mutex
	metas          map[int]*Meta
	metaOrder      []int
	awakened       map[int]int
	stats          map[int]*Stats
	images         map[int]imageAsset
	tagLabels      map[string]string
	matcher        *matcher.Matcher
	elementIDs     map[string]map[int]bool
	nightmareCache map[int][]NightmareEntry
	nameIndex      []nameEntry
	familyIndex    []nameEntry
	signature      string
	lastCheck      time.Time
	lastBuildSecs  float64
	buildCount     int
}

type nameEntry struct {
	Name string
	ID   int
}

// New creates a Store and builds its initial index.
func New(opts Options) (*Store, error) {
	if opts.DB == nil {
		return nil, errors.New("store: nil database")
	}
	if opts.Logf == nil {
		opts.Logf = func(string) {}
	}
	if opts.DatabaseName == "" {
		opts.DatabaseName = filepath.Base(opts.DBPath)
	}
	if opts.DatabaseName == "" || opts.DatabaseName == "." {
		opts.DatabaseName = "summonerswar.db"
	}
	placeholder := opts.PlaceholderSVG
	if len(placeholder) == 0 {
		placeholder = []byte(DefaultPlaceholderSVG)
	}
	s := &Store{
		db:             opts.DB,
		dbPath:         opts.DBPath,
		dbExternal:     opts.DBExternal,
		databaseName:   opts.DatabaseName,
		urlPrefix:      strings.TrimRight(opts.URLPrefix, "/"),
		logf:           opts.Logf,
		placeholderURL: "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(placeholder),
	}
	if err := s.rebuildLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// Logf writes a log line without holding the store lock.
func (s *Store) logLine(format string, args ...any) {
	s.logf(fmt.Sprintf(format, args...))
}

// rebuildLocked rebuilds all in-memory structures. The caller must hold s.mu.
func (s *Store) rebuildLocked() error {
	started := time.Now()
	ctx := context.Background()

	metas, order, stats, tagLabels, links, summaries, err := s.loadCatalogLocked(ctx)
	if err != nil {
		return err
	}
	images, err := s.loadImagesLocked(ctx)
	if err != nil {
		return err
	}
	matchImages, err := s.loadMatchImagesLocked(ctx)
	if err != nil {
		return err
	}
	im, err := s.buildMatcherLocked(matchImages)
	if err != nil {
		return err
	}
	applyLinksAndSummaries(metas, links, summaries, tagLabels)
	awakened := buildAwakenedLinks(metas)
	elementGroups := elementGroupsFor(im.IDs(), metas)
	nameIndex, familyIndex := buildNameIndexes(order, metas, awakened)

	elapsed := time.Since(started)
	s.metas = metas
	s.metaOrder = order
	s.awakened = awakened
	s.stats = stats
	s.images = images
	s.tagLabels = tagLabels
	s.matcher = im
	s.elementIDs = elementGroups
	s.nameIndex = nameIndex
	s.familyIndex = familyIndex
	s.nightmareCache = make(map[int][]NightmareEntry)
	s.buildCount++
	s.lastBuildSecs = elapsed.Seconds()
	s.refreshSignatureLocked()
	s.logLine("index rebuilt: %d monsters, %d icons, %d stat rows in %.2fs",
		len(metas), len(images), len(stats), elapsed.Seconds())
	return nil
}

// reloadCatalogLocked reloads all SQL-backed catalogue data while keeping the
// existing (expensive) image matcher index. Admin edits that do not change
// icons use this path.
func (s *Store) reloadCatalogLocked() error {
	started := time.Now()
	ctx := context.Background()
	metas, order, stats, tagLabels, links, summaries, err := s.loadCatalogLocked(ctx)
	if err != nil {
		return err
	}
	applyLinksAndSummaries(metas, links, summaries, tagLabels)
	awakened := buildAwakenedLinks(metas)
	var ids []int
	if s.matcher != nil {
		ids = s.matcher.IDs()
	}
	elementGroups := elementGroupsFor(ids, metas)
	nameIndex, familyIndex := buildNameIndexes(order, metas, awakened)

	elapsed := time.Since(started)
	s.metas = metas
	s.metaOrder = order
	s.awakened = awakened
	s.stats = stats
	s.tagLabels = tagLabels
	s.elementIDs = elementGroups
	s.nameIndex = nameIndex
	s.familyIndex = familyIndex
	s.nightmareCache = make(map[int][]NightmareEntry)
	s.buildCount++
	s.lastBuildSecs = elapsed.Seconds()
	s.refreshSignatureLocked()
	s.logLine("catalog reloaded: %d monsters, %d stat rows in %.2fs",
		len(metas), len(stats), elapsed.Seconds())
	return nil
}

func (s *Store) loadCatalogLocked(ctx context.Context) (map[int]*Meta, []int, map[int]*Stats,
	map[string]string, map[int][]string, map[int][]CommunitySummary, error) {
	metas, order, err := s.loadMetadata(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	stats, err := s.loadStats(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	tagLabels, links, err := s.loadTagInfo(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	summaries, err := s.loadSummaries(ctx)
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	return metas, order, stats, tagLabels, links, summaries, nil
}

func applyLinksAndSummaries(metas map[int]*Meta, links map[int][]string,
	summaries map[int][]CommunitySummary, tagLabels map[string]string) {
	for mid, meta := range metas {
		filtered := make([]string, 0, len(links[mid]))
		for _, tag := range links[mid] {
			if _, ok := tagLabels[tag]; ok {
				filtered = append(filtered, tag)
			}
		}
		meta.Tags = filtered
		meta.CommunitySummaries = summaries[mid]
	}
}

func (s *Store) loadMetadata(ctx context.Context) (map[int]*Meta, []int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.name, e.name, f.name, f.external_id,
		       p.natural_stars, a.source_filename,
		       p.base_hp, p.base_attack, p.base_defense, p.base_speed, p.crit_rate,
		       ls.attribute, ls.amount, ls.area
		FROM monster_profiles p
		JOIN elements e ON e.id = p.element_id
		LEFT JOIN families f ON f.id = p.family_id
		LEFT JOIN leader_skills ls ON ls.id = p.leader_skill_id
		LEFT JOIN monster_assets a
		       ON a.monster_id = p.id AND a.role = 'icon' AND a.is_primary = 1
		ORDER BY p.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	metas := make(map[int]*Meta)
	order := make([]int, 0)
	for rows.Next() {
		var (
			id                 int
			name, element      sql.NullString
			familyName         sql.NullString
			familyID           sql.NullInt64
			naturalStars       sql.NullInt64
			imageFilename      sql.NullString
			baseHP, baseAttack sql.NullInt64
			baseDefense        sql.NullInt64
			baseSpeed          sql.NullInt64
			critRate           sql.NullInt64
			leaderAttr         sql.NullString
			leaderAmount       sql.NullInt64
			leaderArea         sql.NullString
		)
		if err := rows.Scan(
			&id, &name, &element, &familyName, &familyID, &naturalStars,
			&imageFilename, &baseHP, &baseAttack, &baseDefense, &baseSpeed,
			&critRate, &leaderAttr, &leaderAmount, &leaderArea,
		); err != nil {
			return nil, nil, err
		}
		meta := &Meta{
			ID:                   id,
			Name:                 ptrString(name),
			Element:              ptrString(element),
			FamilyName:           ptrString(familyName),
			FamilyID:             ptrInt(familyID),
			NaturalStars:         ptrInt(naturalStars),
			ImageFilename:        ptrString(imageFilename),
			BaseHP:               ptrInt(baseHP),
			BaseAttack:           ptrInt(baseAttack),
			BaseDefense:          ptrInt(baseDefense),
			BaseSpeed:            ptrInt(baseSpeed),
			CritRate:             ptrInt(critRate),
			LeaderSkillAttribute: ptrString(leaderAttr),
			LeaderSkillAmount:    ptrInt(leaderAmount),
			LeaderSkillArea:      ptrString(leaderArea),
			Tags:                 []string{},
		}
		metas[id] = meta
		order = append(order, id)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return metas, order, nil
}

func (s *Store) loadStats(ctx context.Context) (map[int]*Stats, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT ms.monster_id, ms.pick_count, ms.win_count, ms.ban_count, ms.lead_count,
		       ms.pick_rate, ms.win_rate, ms.ban_rate, ms.lead_rate
		FROM monster_stat_rows ms
		JOIN data_snapshots ds ON ds.id = ms.snapshot_id AND ds.is_current = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stats := make(map[int]*Stats)
	for rows.Next() {
		var (
			id                                       int
			pickCount, winCount, banCount, leadCount sql.NullInt64
			pickRate, winRate, banRate, leadRate     sql.NullFloat64
		)
		if err := rows.Scan(&id, &pickCount, &winCount, &banCount, &leadCount,
			&pickRate, &winRate, &banRate, &leadRate); err != nil {
			return nil, err
		}
		stats[id] = &Stats{
			PickCount: ptrInt(pickCount),
			WinCount:  ptrInt(winCount),
			BanCount:  ptrInt(banCount),
			LeadCount: ptrInt(leadCount),
			PickRate:  ptrFloat(pickRate),
			WinRate:   ptrFloat(winRate),
			BanRate:   ptrFloat(banRate),
			LeadRate:  ptrFloat(leadRate),
		}
	}
	return stats, rows.Err()
}

func (s *Store) loadTagInfo(ctx context.Context) (map[string]string, map[int][]string, error) {
	labels := make(map[string]string)
	rows, err := s.db.QueryContext(ctx, `SELECT key, label FROM tags ORDER BY sort_order, key`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var key, label string
		if err := rows.Scan(&key, &label); err != nil {
			rows.Close()
			return nil, nil, err
		}
		labels[key] = label
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	rows.Close()

	links := make(map[int][]string)
	rows, err = s.db.QueryContext(ctx,
		`SELECT monster_id, tag_key FROM monster_tag_links ORDER BY monster_id, tag_key`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var tag string
		if err := rows.Scan(&id, &tag); err != nil {
			return nil, nil, err
		}
		links[id] = append(links[id], tag)
	}
	return labels, links, rows.Err()
}

func (s *Store) loadSummaries(ctx context.Context) (map[int][]CommunitySummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, monster_id, top_rune_set, total_builds_analyzed, is_primary
		FROM monster_community_summaries
		ORDER BY monster_id, is_primary DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int][]CommunitySummary)
	for rows.Next() {
		var (
			id        int
			monsterID int
			runeSet   sql.NullString
			total     sql.NullInt64
			isPrimary sql.NullInt64
		)
		if err := rows.Scan(&id, &monsterID, &runeSet, &total, &isPrimary); err != nil {
			return nil, err
		}
		summary := CommunitySummary{
			ID:                  id,
			TopRuneSet:          ptrString(runeSet),
			TotalBuildsAnalyzed: int(intValue(ptrInt(total))),
			IsPrimary:           isPrimary.Valid && isPrimary.Int64 != 0,
		}
		out[monsterID] = append(out[monsterID], summary)
	}
	return out, rows.Err()
}

func (s *Store) loadImagesLocked(ctx context.Context) (map[int]imageAsset, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT monster_id, filename, source_filename, mime, width, height, byte_size, sha256
		FROM monster_assets
		WHERE role = 'icon' AND is_primary = 1
		ORDER BY monster_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int]imageAsset)
	for rows.Next() {
		var (
			monsterID      int
			filename, mime string
			sourceFilename sql.NullString
			sha256         string
			width, height  sql.NullInt64
			size           int64
		)
		if err := rows.Scan(&monsterID, &filename, &sourceFilename, &mime,
			&width, &height, &size, &sha256); err != nil {
			return nil, err
		}
		out[monsterID] = imageAsset{
			Name:           filename,
			SourceFilename: ptrString(sourceFilename),
			Mime:           mime,
			Width:          ptrInt(width),
			Height:         ptrInt(height),
			Size:           size,
			SHA256:         sha256,
		}
	}
	return out, rows.Err()
}

// loadMatchImagesLocked returns the icons used for image matching.  Base-form
// monsters keep their pre-awakening icon as a "match" asset so an uploaded
// unawakened icon still resolves to the right entry, while the primary icon
// shown by the UI is always the awakened one.
func (s *Store) loadMatchImagesLocked(ctx context.Context) (map[int]imageAsset, error) {
	out, err := s.loadImagesLocked(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT monster_id, filename, source_filename, mime, width, height, byte_size, sha256
		FROM monster_assets
		WHERE role = 'match'
		ORDER BY monster_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			monsterID      int
			filename, mime string
			sourceFilename sql.NullString
			sha256         string
			width, height  sql.NullInt64
			size           int64
		)
		if err := rows.Scan(&monsterID, &filename, &sourceFilename, &mime,
			&width, &height, &size, &sha256); err != nil {
			return nil, err
		}
		out[monsterID] = imageAsset{
			Name:           filename,
			SourceFilename: ptrString(sourceFilename),
			Mime:           mime,
			Width:          ptrInt(width),
			Height:         ptrInt(height),
			Size:           size,
			SHA256:         sha256,
		}
	}
	return out, rows.Err()
}

func (s *Store) buildMatcherLocked(images map[int]imageAsset) (*matcher.Matcher, error) {
	imageNames := make(map[int]string, len(images))
	for id, asset := range images {
		imageNames[id] = asset.Name
	}
	return matcher.New(imageNames, func(name string) ([]byte, error) {
		asset, ok, err := s.ReadAsset(name)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("asset %q not found", name)
		}
		return asset.Data, nil
	}, s.logf), nil
}

func elementGroupsFor(ids []int, metas map[int]*Meta) map[string]map[int]bool {
	groups := make(map[string]map[int]bool)
	for _, id := range ids {
		meta, ok := metas[id]
		if !ok {
			continue
		}
		element := meta.Element
		if element == nil || *element == "" {
			continue
		}
		group := groups[*element]
		if group == nil {
			group = make(map[int]bool)
			groups[*element] = group
		}
		group[id] = true
	}
	return groups
}

// buildAwakenedLinks maps a pre-awakening base-form id (…01–…05) to its
// awakened id (…11–…15) when both entries exist for the same family/element.
// The public catalogue exposes only the awakened entry; the base entry is kept
// in the database for compatibility and pre-awakening image recognition.
func buildAwakenedLinks(metas map[int]*Meta) map[int]int {
	links := make(map[int]int)
	for id, meta := range metas {
		if meta == nil {
			continue
		}
		tail := id % 100
		if tail < 1 || tail > 5 {
			continue
		}
		sibling := metas[id+10]
		if sibling == nil {
			continue
		}
		element := normalizeNameValue(meta.Element)
		family := normalizeNameValue(meta.FamilyName)
		if element == "" || family == "" {
			continue
		}
		if element != normalizeNameValue(sibling.Element) ||
			family != normalizeNameValue(sibling.FamilyName) {
			continue
		}
		links[id] = id + 10
	}
	return links
}

func (s *Store) canonicalIDLocked(id int) int {
	if s.awakened != nil {
		if canonical, ok := s.awakened[id]; ok {
			return canonical
		}
	}
	return id
}

func (s *Store) isBaseFormLocked(id int) bool {
	_, ok := s.awakened[id]
	return ok
}

func buildNameIndexes(order []int, metas map[int]*Meta, hidden map[int]int) ([]nameEntry, []nameEntry) {
	nameIndex := make([]nameEntry, 0, len(order))
	familyIndex := make([]nameEntry, 0, len(order))
	for _, id := range order {
		if _, ok := hidden[id]; ok {
			continue
		}
		meta := metas[id]
		if meta == nil {
			continue
		}
		if name := normalizeNameValue(meta.Name); name != "" {
			nameIndex = append(nameIndex, nameEntry{Name: name, ID: id})
		}
		if family := normalizeNameValue(meta.FamilyName); family != "" {
			familyIndex = append(familyIndex, nameEntry{Name: family, ID: id})
		}
	}
	return nameIndex, familyIndex
}

func (s *Store) refreshSignatureLocked() {
	if s.dbExternal {
		s.signature = s.computeSignatureLocked()
	} else {
		s.signature = ""
	}
	s.lastCheck = time.Now()
}

// computeSignatureLocked fingerprints the writable database file.
func (s *Store) computeSignatureLocked() string {
	if !s.dbExternal || s.dbPath == "" {
		return ""
	}
	st, err := os.Stat(s.dbPath)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("db:%s:%d:%d", s.dbPath, st.ModTime().UnixNano(), st.Size())
}

func (s *Store) ensureFreshLocked() error {
	if !s.dbExternal {
		return nil
	}
	now := time.Now()
	if now.Sub(s.lastCheck) < time.Second {
		return nil
	}
	if s.computeSignatureLocked() == s.signature {
		s.lastCheck = now
		return nil
	}
	s.lastCheck = now
	s.logLine("database changed; rebuilding index…")
	return s.rebuildLocked()
}

// Rebuild reloads the database and rebuilds the image index.
func (s *Store) Rebuild() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rebuildLocked()
}

// Status returns index statistics.
func (s *Store) Status() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *Store) statusLocked() map[string]any {
	withMetadata := 0
	tagged := 0
	visible := 0
	visibleIcons := 0
	for id, meta := range s.metas {
		if s.isBaseFormLocked(id) {
			continue
		}
		visible++
		if _, ok := s.images[id]; ok {
			visibleIcons++
		}
		if meta.Name != nil && *meta.Name != "" {
			withMetadata++
		}
		if len(meta.Tags) > 0 {
			tagged++
		}
	}
	imageCount := 0
	imageErrors := 0
	duplicateGroups := 0
	if s.matcher != nil {
		imageCount = s.matcher.Len()
		imageErrors = len(s.matcher.Errors())
		duplicateGroups = s.matcher.DuplicateGroupCount()
	}
	missing := 0
	if s.metas != nil && s.images != nil {
		missing = visible - visibleIcons
	}
	return map[string]any{
		"monsters":              visible,
		"with_metadata":         withMetadata,
		"icons":                 visibleIcons,
		"missing_icons":         missing,
		"stats":                 len(s.stats),
		"tagged":                tagged,
		"image_index":           imageCount,
		"image_errors":          imageErrors,
		"build_seconds":         roundTo(s.lastBuildSecs, 3),
		"build_count":           s.buildCount,
		"duplicate_icon_groups": duplicateGroups,
		"url_prefix":            s.urlPrefix,
		"database":              s.databaseName,
	}
}

func (s *Store) loadNightmare(id int) []NightmareEntry {
	if entries, ok := s.nightmareCache[id]; ok {
		return entries
	}
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT nm.opponent1_monster_id, nm.opponent2_monster_id,
		       nm.win_rate, nm.win_total, nm.pick_total
		FROM nightmare_matchups nm
		JOIN data_snapshots ds ON ds.id = nm.snapshot_id AND ds.is_current = 1
		WHERE nm.monster_id = ?
		ORDER BY nm.pick_total DESC, nm.win_total DESC`, id)
	if err != nil {
		s.logLine("nightmare query error: %v", err)
		entries := []NightmareEntry{}
		s.nightmareCache[id] = entries
		return entries
	}
	defer rows.Close()
	entries := make([]NightmareEntry, 0)
	for rows.Next() {
		var (
			o1, o2              int
			winRate             sql.NullFloat64
			winTotal, pickTotal sql.NullInt64
		)
		if err := rows.Scan(&o1, &o2, &winRate, &winTotal, &pickTotal); err != nil {
			s.logLine("nightmare scan error: %v", err)
			continue
		}
		entries = append(entries, NightmareEntry{
			Opponent1: o1,
			Opponent2: o2,
			WinRate:   ptrFloat(winRate),
			WinTotal:  ptrInt(winTotal),
			PickTotal: ptrInt(pickTotal),
		})
	}
	s.nightmareCache[id] = entries
	return entries
}

// ReadAsset reads a stored asset by filename.
func (s *Store) ReadAsset(filename string) (*Asset, bool, error) {
	row := s.db.QueryRowContext(context.Background(), `
		SELECT id, monster_id, role, filename, source_filename, mime, width, height,
		       byte_size, sha256, is_primary, data
		FROM monster_assets WHERE filename = ? LIMIT 1`, filename)
	var (
		asset          Asset
		sourceFilename sql.NullString
		width, height  sql.NullInt64
		isPrimary      sql.NullInt64
	)
	if err := row.Scan(&asset.ID, &asset.MonsterID, &asset.Role, &asset.Filename,
		&sourceFilename, &asset.Mime, &width, &height, &asset.Size, &asset.SHA256,
		&isPrimary, &asset.Data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	asset.SourceFilename = ptrString(sourceFilename)
	asset.Width = ptrInt(width)
	asset.Height = ptrInt(height)
	asset.IsPrimary = isPrimary.Valid && isPrimary.Int64 != 0
	return &asset, true, nil
}

func ptrString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	value := v.String
	return &value
}

func ptrInt(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	value := int(v.Int64)
	return &value
}

func ptrFloat(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	value := v.Float64
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	return &value
}

func roundTo(v float64, places int) float64 {
	scale := math.Pow(10, float64(places))
	return math.Round(v*scale) / scale
}

func intValue(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}
