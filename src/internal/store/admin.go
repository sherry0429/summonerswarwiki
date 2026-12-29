package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sherry0429/summonerswarwiki/src/internal/imgutil"
)

// AdminError is an expected admin API error with an HTTP status.
type AdminError struct {
	Status  int
	Message string
}

func (e *AdminError) Error() string { return e.Message }

func adminError(status int, format string, args ...any) error {
	return &AdminError{Status: status, Message: fmt.Sprintf(format, args...)}
}

func adminNotFound(kind string, id any) error {
	return adminError(http.StatusNotFound, "%s %v 不存在", kind, id)
}

func adminConflict(format string, args ...any) error {
	return adminError(http.StatusConflict, format, args...)
}

func adminBadRequest(format string, args ...any) error {
	return adminError(http.StatusBadRequest, format, args...)
}

func isUniqueConstraintError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}

func isForeignKeyError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "foreign key constraint failed")
}

func nowTimestamp() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// LeaderSkillInput is the admin payload for a monster's leader skill.
type LeaderSkillInput struct {
	Attribute *string `json:"attribute"`
	Amount    *int    `json:"amount"`
	Area      *string `json:"area"`
}

// CommunitySummaryInput is one admin-managed community build summary.
type CommunitySummaryInput struct {
	TopRuneSet          *string `json:"top_rune_set"`
	TotalBuildsAnalyzed *int    `json:"total_builds_analyzed"`
	IsPrimary           *bool   `json:"is_primary"`
}

// StatsInput is the admin payload for the current PvP statistics row.
type StatsInput struct {
	PickCount *int     `json:"pick_count"`
	WinCount  *int     `json:"win_count"`
	BanCount  *int     `json:"ban_count"`
	LeadCount *int     `json:"lead_count"`
	PickRate  *float64 `json:"pick_rate"`
	WinRate   *float64 `json:"win_rate"`
	BanRate   *float64 `json:"ban_rate"`
	LeadRate  *float64 `json:"lead_rate"`
}

// MonsterInput is the full-replacement admin payload for a monster.
type MonsterInput struct {
	ID                 int                     `json:"id"`
	Name               string                  `json:"name"`
	Element            string                  `json:"element"`
	ElementID          *int                    `json:"element_id"`
	FamilyID           *int                    `json:"family_id"`
	FamilyName         *string                 `json:"family_name"`
	NaturalStars       *int                    `json:"natural_stars"`
	BaseHP             *int                    `json:"base_hp"`
	BaseAttack         *int                    `json:"base_attack"`
	BaseDefense        *int                    `json:"base_defense"`
	BaseSpeed          *int                    `json:"base_speed"`
	CritRate           *int                    `json:"crit_rate"`
	LeaderSkill        *LeaderSkillInput       `json:"leader_skill"`
	Tags               []string                `json:"tags"`
	CommunitySummaries []CommunitySummaryInput `json:"community_summaries"`
	Stats              *StatsInput             `json:"stats"`
}

// NightmareInput is the admin payload for one nightmare matchup.
type NightmareInput struct {
	MonsterID          int      `json:"monster_id"`
	Opponent1MonsterID int      `json:"opponent1_monster_id"`
	Opponent2MonsterID int      `json:"opponent2_monster_id"`
	WinRate            *float64 `json:"win_rate"`
	WinTotal           *int     `json:"win_total"`
	PickTotal          *int     `json:"pick_total"`
}

// TagInput is the admin payload for a tag definition.
type TagInput struct {
	Key         string  `json:"key"`
	Label       string  `json:"label"`
	Category    *string `json:"category"`
	Description *string `json:"description"`
	SortOrder   *int    `json:"sort_order"`
}

// FamilyInput is the admin payload for a family.
type FamilyInput struct {
	Name       string  `json:"name"`
	ExternalID *int    `json:"external_id"`
	Notes      *string `json:"notes"`
}

func cleanOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func resolveFamilyID(ctx context.Context, tx *sql.Tx, familyID *int, familyName *string) (*int, error) {
	if familyID != nil {
		var id int
		err := tx.QueryRowContext(ctx, `SELECT id FROM families WHERE id = ?`, *familyID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, adminBadRequest("family_id %d 不存在", *familyID)
		}
		if err != nil {
			return nil, err
		}
		return &id, nil
	}
	name := cleanOptionalString(familyName)
	if name == nil {
		return nil, nil
	}
	var id int
	err := tx.QueryRowContext(ctx, `SELECT id FROM families WHERE name = ? COLLATE NOCASE`, *name).Scan(&id)
	if err == nil {
		return &id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO families (name, created_at, updated_at) VALUES (?, ?, ?)`,
		*name, nowTimestamp(), nowTimestamp())
	if err != nil {
		return nil, err
	}
	newID, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	value := int(newID)
	return &value, nil
}

func resolveElementID(ctx context.Context, tx *sql.Tx, element string, elementID *int) (int, error) {
	if elementID != nil {
		var id int
		err := tx.QueryRowContext(ctx, `SELECT id FROM elements WHERE id = ?`, *elementID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, adminBadRequest("element_id %d 不存在", *elementID)
		}
		return id, err
	}
	key := strings.ToLower(strings.TrimSpace(element))
	if key == "" {
		return 0, adminBadRequest("请选择元素")
	}
	var id int
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM elements WHERE lower(key) = ? OR lower(name) = ? LIMIT 1`, key, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, adminBadRequest("元素 %q 不存在", element)
	}
	return id, err
}

func ensureLeaderSkill(ctx context.Context, tx *sql.Tx, skill *LeaderSkillInput) (*int, error) {
	if skill == nil {
		return nil, nil
	}
	attribute := cleanOptionalString(skill.Attribute)
	area := cleanOptionalString(skill.Area)
	amount := skill.Amount
	if attribute == nil && amount == nil && area == nil {
		return nil, nil
	}
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO leader_skills (attribute, amount, area, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)`,
		nullableAny(attribute), nullableAny(amount), nullableAny(area), nowTimestamp(), nowTimestamp())
	if err != nil {
		return nil, err
	}
	var id int
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM leader_skills WHERE attribute IS ? AND amount IS ? AND area IS ? LIMIT 1`,
		nullableAny(attribute), nullableAny(amount), nullableAny(area)).Scan(&id)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func nullableAny[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func validateMonsterInput(ctx context.Context, tx *sql.Tx, input MonsterInput) error {
	if input.ID <= 0 {
		return adminBadRequest("魔灵 ID 必须是正整数")
	}
	if strings.TrimSpace(input.Name) == "" {
		return adminBadRequest("魔灵名称不能为空")
	}
	if input.NaturalStars != nil && (*input.NaturalStars < 1 || *input.NaturalStars > 6) {
		return adminBadRequest("natural_stars 必须在 1–6 之间")
	}
	for name, value := range map[string]*int{
		"base_hp": input.BaseHP, "base_attack": input.BaseAttack,
		"base_defense": input.BaseDefense, "base_speed": input.BaseSpeed,
	} {
		if value != nil && *value < 0 {
			return adminBadRequest("%s 不能为负数", name)
		}
	}
	if input.CritRate != nil && (*input.CritRate < 0 || *input.CritRate > 100) {
		return adminBadRequest("crit_rate 必须在 0–100 之间")
	}
	for i, summary := range input.CommunitySummaries {
		if summary.TotalBuildsAnalyzed != nil && *summary.TotalBuildsAnalyzed < 0 {
			return adminBadRequest("第 %d 条社区统计的样本数不能为负数", i+1)
		}
	}
	if input.Stats != nil {
		for name, value := range map[string]*int{
			"pick_count": input.Stats.PickCount, "win_count": input.Stats.WinCount,
			"ban_count": input.Stats.BanCount, "lead_count": input.Stats.LeadCount,
		} {
			if value != nil && *value < 0 {
				return adminBadRequest("stats.%s 不能为负数", name)
			}
		}
		for name, value := range map[string]*float64{
			"pick_rate": input.Stats.PickRate, "win_rate": input.Stats.WinRate,
			"ban_rate": input.Stats.BanRate, "lead_rate": input.Stats.LeadRate,
		} {
			if value != nil && *value < 0 {
				return adminBadRequest("stats.%s 不能为负数", name)
			}
		}
	}
	for _, tag := range input.Tags {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM tags WHERE key = ?`, tag).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return adminBadRequest("标签 %q 不存在", tag)
			}
			return err
		}
	}
	return nil
}

func currentSnapshotID(ctx context.Context, tx *sql.Tx) (int, error) {
	var id int
	err := tx.QueryRowContext(ctx, `SELECT id FROM data_snapshots WHERE is_current = 1 LIMIT 1`).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	now := nowTimestamp()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO data_snapshots (slug, label, source, captured_at, is_current, created_at, updated_at)
		VALUES ('current', '当前数据', 'admin', ?, 1, ?, ?)`, now, now, now)
	if err != nil {
		return 0, err
	}
	id64, err := result.LastInsertId()
	return int(id64), err
}

func (s *Store) saveMonsterLocked(input MonsterInput, create bool) (map[string]any, error) {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if err := validateMonsterInput(ctx, tx, input); err != nil {
		return nil, err
	}
	var existing int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM monster_profiles WHERE id = ?`, input.ID).Scan(&existing)
	if create {
		if err == nil {
			return nil, adminConflict("魔灵 %d 已存在", input.ID)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	} else {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, adminNotFound("魔灵", input.ID)
		}
		if err != nil {
			return nil, err
		}
	}

	elementID, err := resolveElementID(ctx, tx, input.Element, input.ElementID)
	if err != nil {
		return nil, err
	}
	familyID, err := resolveFamilyID(ctx, tx, input.FamilyID, input.FamilyName)
	if err != nil {
		return nil, err
	}
	leaderSkillID, err := ensureLeaderSkill(ctx, tx, input.LeaderSkill)
	if err != nil {
		return nil, err
	}
	now := nowTimestamp()
	name := strings.TrimSpace(input.Name)
	if create {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO monster_profiles (
				id, name, element_id, family_id, natural_stars,
				base_hp, base_attack, base_defense, base_speed, crit_rate,
				leader_skill_id, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			input.ID, name, elementID, nullableAny(familyID), nullableAny(input.NaturalStars),
			nullableAny(input.BaseHP), nullableAny(input.BaseAttack), nullableAny(input.BaseDefense),
			nullableAny(input.BaseSpeed), nullableAny(input.CritRate), nullableAny(leaderSkillID),
			now, now)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE monster_profiles SET
				name = ?, element_id = ?, family_id = ?, natural_stars = ?,
				base_hp = ?, base_attack = ?, base_defense = ?, base_speed = ?, crit_rate = ?,
				leader_skill_id = ?, updated_at = ?
			WHERE id = ?`,
			name, elementID, nullableAny(familyID), nullableAny(input.NaturalStars),
			nullableAny(input.BaseHP), nullableAny(input.BaseAttack), nullableAny(input.BaseDefense),
			nullableAny(input.BaseSpeed), nullableAny(input.CritRate), nullableAny(leaderSkillID),
			now, input.ID)
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM monster_tag_links WHERE monster_id = ?`, input.ID); err != nil {
		return nil, err
	}
	seenTags := make(map[string]bool, len(input.Tags))
	for _, tag := range input.Tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || seenTags[tag] {
			continue
		}
		seenTags[tag] = true
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO monster_tag_links (monster_id, tag_key) VALUES (?, ?)`, input.ID, tag); err != nil {
			return nil, err
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM monster_community_summaries WHERE monster_id = ?`, input.ID); err != nil {
		return nil, err
	}
	primaryIndex := -1
	for i, summary := range input.CommunitySummaries {
		if summary.IsPrimary != nil && *summary.IsPrimary {
			if primaryIndex != -1 {
				return nil, adminBadRequest("社区统计只能有一个主记录")
			}
			primaryIndex = i
		}
	}
	if len(input.CommunitySummaries) > 0 && primaryIndex == -1 {
		primaryIndex = 0
	}
	for i, summary := range input.CommunitySummaries {
		total := 0
		if summary.TotalBuildsAnalyzed != nil {
			total = *summary.TotalBuildsAnalyzed
		}
		isPrimary := 0
		if i == primaryIndex {
			isPrimary = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO monster_community_summaries (
				monster_id, top_rune_set, total_builds_analyzed, is_primary,
				source, created_at, updated_at
			) VALUES (?, ?, ?, ?, 'admin', ?, ?)`,
			input.ID, nullableAny(cleanOptionalString(summary.TopRuneSet)), total, isPrimary,
			now, now); err != nil {
			return nil, err
		}
	}

	snapshotID, err := currentSnapshotID(ctx, tx)
	if err != nil {
		return nil, err
	}
	if input.Stats == nil {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM monster_stat_rows WHERE snapshot_id = ? AND monster_id = ?`,
			snapshotID, input.ID); err != nil {
			return nil, err
		}
	} else {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO monster_stat_rows (
				snapshot_id, monster_id, pick_count, win_count, ban_count, lead_count,
				pick_rate, win_rate, ban_rate, lead_rate, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(snapshot_id, monster_id) DO UPDATE SET
				pick_count = excluded.pick_count,
				win_count = excluded.win_count,
				ban_count = excluded.ban_count,
				lead_count = excluded.lead_count,
				pick_rate = excluded.pick_rate,
				win_rate = excluded.win_rate,
				ban_rate = excluded.ban_rate,
				lead_rate = excluded.lead_rate,
				updated_at = excluded.updated_at`,
			snapshotID, input.ID, nullableAny(input.Stats.PickCount), nullableAny(input.Stats.WinCount),
			nullableAny(input.Stats.BanCount), nullableAny(input.Stats.LeadCount),
			nullableAny(input.Stats.PickRate), nullableAny(input.Stats.WinRate),
			nullableAny(input.Stats.BanRate), nullableAny(input.Stats.LeadRate), now)
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.reloadCatalogLocked(); err != nil {
		return nil, err
	}
	return s.adminMonsterDetailLocked(input.ID)
}

// AdminCreateMonster creates a monster and its nested tags/stats/summaries.
func (s *Store) AdminCreateMonster(input MonsterInput) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveMonsterLocked(input, true)
}

// AdminUpdateMonster replaces a monster and its nested records.
func (s *Store) AdminUpdateMonster(id int, input MonsterInput) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	input.ID = id
	return s.saveMonsterLocked(input, false)
}

// AdminDeleteMonster deletes a monster; related rows cascade.
func (s *Store) AdminDeleteMonster(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	result, err := s.db.ExecContext(ctx, `DELETE FROM monster_profiles WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return adminNotFound("魔灵", id)
	}
	return s.rebuildLocked()
}

// AdminMonsterDetail returns the full editable representation of a monster.
func (s *Store) AdminMonsterDetail(id int) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.adminMonsterDetailLocked(id)
}

func (s *Store) adminMonsterDetailLocked(id int) (map[string]any, error) {
	ctx := context.Background()
	var (
		name, elementKey, elementName string
		elementID                     int
		familyID, familyExternalID    sql.NullInt64
		familyName                    sql.NullString
		naturalStars                  sql.NullInt64
		baseHP, baseAttack            sql.NullInt64
		baseDefense, baseSpeed        sql.NullInt64
		critRate                      sql.NullInt64
		leaderID                      sql.NullInt64
		leaderAttribute               sql.NullString
		leaderAmount                  sql.NullInt64
		leaderArea                    sql.NullString
		createdAt, updatedAt          string
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT p.id, p.name, e.id, e.key, e.name, p.family_id, f.name, f.external_id,
		       p.natural_stars, p.base_hp, p.base_attack, p.base_defense, p.base_speed,
		       p.crit_rate, p.leader_skill_id, ls.attribute, ls.amount, ls.area,
		       p.created_at, p.updated_at
		FROM monster_profiles p
		JOIN elements e ON e.id = p.element_id
		LEFT JOIN families f ON f.id = p.family_id
		LEFT JOIN leader_skills ls ON ls.id = p.leader_skill_id
		WHERE p.id = ?`, id).Scan(
		&id, &name, &elementID, &elementKey, &elementName, &familyID, &familyName, &familyExternalID,
		&naturalStars, &baseHP, &baseAttack, &baseDefense, &baseSpeed, &critRate,
		&leaderID, &leaderAttribute, &leaderAmount, &leaderArea, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, adminNotFound("魔灵", id)
	}
	if err != nil {
		return nil, err
	}

	var leaderSkill any
	if leaderID.Valid {
		leaderSkill = map[string]any{
			"id":        int(leaderID.Int64),
			"attribute": nullableStringValue(leaderAttribute),
			"amount":    nullableIntValue(leaderAmount),
			"area":      nullableStringValue(leaderArea),
		}
	}

	tags := make([]any, 0)
	tagRows, err := s.db.QueryContext(ctx, `
		SELECT t.key, t.label FROM monster_tag_links l
		JOIN tags t ON t.key = l.tag_key
		WHERE l.monster_id = ?
		ORDER BY t.sort_order, t.key`, id)
	if err != nil {
		return nil, err
	}
	for tagRows.Next() {
		var key, label string
		if err := tagRows.Scan(&key, &label); err != nil {
			tagRows.Close()
			return nil, err
		}
		tags = append(tags, map[string]any{"key": key, "label": label})
	}
	if err := tagRows.Err(); err != nil {
		tagRows.Close()
		return nil, err
	}
	tagRows.Close()

	summaries := make([]any, 0)
	summaryRows, err := s.db.QueryContext(ctx, `
		SELECT id, top_rune_set, total_builds_analyzed, is_primary
		FROM monster_community_summaries
		WHERE monster_id = ?
		ORDER BY is_primary DESC, id`, id)
	if err != nil {
		return nil, err
	}
	for summaryRows.Next() {
		var rowID, total int
		var runeSet sql.NullString
		var isPrimary int
		if err := summaryRows.Scan(&rowID, &runeSet, &total, &isPrimary); err != nil {
			summaryRows.Close()
			return nil, err
		}
		summaries = append(summaries, map[string]any{
			"id":                    rowID,
			"top_rune_set":          nullableStringValue(runeSet),
			"total_builds_analyzed": total,
			"is_primary":            isPrimary != 0,
		})
	}
	if err := summaryRows.Err(); err != nil {
		summaryRows.Close()
		return nil, err
	}
	summaryRows.Close()

	var stats any
	statRow := s.db.QueryRowContext(ctx, `
		SELECT ms.snapshot_id, ms.pick_count, ms.win_count, ms.ban_count, ms.lead_count,
		       ms.pick_rate, ms.win_rate, ms.ban_rate, ms.lead_rate
		FROM monster_stat_rows ms
		JOIN data_snapshots ds ON ds.id = ms.snapshot_id AND ds.is_current = 1
		WHERE ms.monster_id = ? LIMIT 1`, id)
	var (
		snapshotID                           int
		pickCount, winCount, banCount        sql.NullInt64
		leadCount                            sql.NullInt64
		pickRate, winRate, banRate, leadRate sql.NullFloat64
	)
	switch err := statRow.Scan(&snapshotID, &pickCount, &winCount, &banCount, &leadCount,
		&pickRate, &winRate, &banRate, &leadRate); err {
	case nil:
		stats = map[string]any{
			"snapshot_id": snapshotID,
			"pick_count":  nullableIntValue(pickCount),
			"win_count":   nullableIntValue(winCount),
			"ban_count":   nullableIntValue(banCount),
			"lead_count":  nullableIntValue(leadCount),
			"pick_rate":   nullableFloatValue(pickRate),
			"win_rate":    nullableFloatValue(winRate),
			"ban_rate":    nullableFloatValue(banRate),
			"lead_rate":   nullableFloatValue(leadRate),
		}
	case sql.ErrNoRows:
	default:
		return nil, err
	}

	var icon any
	iconRow := s.db.QueryRowContext(ctx, `
		SELECT id, filename, source_filename, mime, width, height, byte_size, sha256
		FROM monster_assets
		WHERE monster_id = ? AND role = 'icon' AND is_primary = 1 LIMIT 1`, id)
	var (
		assetID        int
		filename       string
		sourceFilename sql.NullString
		mimeType       string
		width, height  sql.NullInt64
		byteSize       int64
		sha256Value    string
	)
	switch err := iconRow.Scan(&assetID, &filename, &sourceFilename, &mimeType,
		&width, &height, &byteSize, &sha256Value); err {
	case nil:
		icon = map[string]any{
			"id":              assetID,
			"filename":        filename,
			"source_filename": nullableStringValue(sourceFilename),
			"mime":            mimeType,
			"width":           nullableIntValue(width),
			"height":          nullableIntValue(height),
			"byte_size":       byteSize,
			"sha256":          sha256Value,
			"url":             s.urlPrefix + "/images/" + url.PathEscape(filename),
		}
	case sql.ErrNoRows:
	default:
		return nil, err
	}

	return map[string]any{
		"id":                  id,
		"name":                name,
		"element":             elementKey,
		"element_id":          elementID,
		"element_name":        elementName,
		"family_id":           nullableIntValue(familyID),
		"family_name":         nullableStringValue(familyName),
		"family_external_id":  nullableIntValue(familyExternalID),
		"natural_stars":       nullableIntValue(naturalStars),
		"base_hp":             nullableIntValue(baseHP),
		"base_attack":         nullableIntValue(baseAttack),
		"base_defense":        nullableIntValue(baseDefense),
		"base_speed":          nullableIntValue(baseSpeed),
		"crit_rate":           nullableIntValue(critRate),
		"leader_skill":        leaderSkill,
		"tags":                tags,
		"community_summaries": summaries,
		"stats":               stats,
		"icon":                icon,
		"created_at":          createdAt,
		"updated_at":          updatedAt,
	}, nil
}

func nullableStringValue(value sql.NullString) any {
	if !value.Valid {
		return nil
	}
	return value.String
}

func nullableIntValue(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return int(value.Int64)
}

func nullableFloatValue(value sql.NullFloat64) any {
	if !value.Valid {
		return nil
	}
	return value.Float64
}

// AdminListMonsters returns a compact, searchable monster list.
func (s *Store) AdminListMonsters(query string, limit, offset int) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 50
	}
	if limit > 5000 {
		limit = 5000
	}
	if offset < 0 {
		offset = 0
	}
	ctx := context.Background()
	// Hide pre-awakening base rows from the admin catalogue as well; they stay
	// addressable by id, but the list should show one row per character.
	visible := `NOT (p.id % 100 BETWEEN 1 AND 5 AND EXISTS (
		SELECT 1 FROM monster_profiles q
		WHERE q.id = p.id + 10
		  AND q.element_id = p.element_id
		  AND q.family_id IS p.family_id))`
	where := visible
	args := make([]any, 0, 3)
	query = strings.TrimSpace(query)
	if query != "" {
		where = "(p.name LIKE ? COLLATE NOCASE OR CAST(p.id AS TEXT) LIKE ?) AND " + visible
		like := "%" + query + "%"
		args = append(args, like, like)
	}
	var total int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM monster_profiles p WHERE `+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.name, e.key, e.name, p.family_id, f.name, p.natural_stars,
		       a.filename, p.updated_at,
		       EXISTS(SELECT 1 FROM monster_stat_rows ms
		              JOIN data_snapshots ds ON ds.id = ms.snapshot_id AND ds.is_current = 1
		              WHERE ms.monster_id = p.id)
		FROM monster_profiles p
		JOIN elements e ON e.id = p.element_id
		LEFT JOIN families f ON f.id = p.family_id
		LEFT JOIN monster_assets a
		       ON a.monster_id = p.id AND a.role = 'icon' AND a.is_primary = 1
		WHERE `+where+`
		ORDER BY p.id
		LIMIT ? OFFSET ?`, listArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	monsters := make([]any, 0)
	for rows.Next() {
		var (
			id                            int
			name, elementKey, elementName string
			familyID                      sql.NullInt64
			familyName                    sql.NullString
			naturalStars                  sql.NullInt64
			iconFilename                  sql.NullString
			updatedAt                     string
			hasStats                      int
		)
		if err := rows.Scan(&id, &name, &elementKey, &elementName, &familyID, &familyName,
			&naturalStars, &iconFilename, &updatedAt, &hasStats); err != nil {
			return nil, err
		}
		var iconURL any
		if iconFilename.Valid {
			iconURL = s.urlPrefix + "/images/" + url.PathEscape(iconFilename.String)
		}
		monsters = append(monsters, map[string]any{
			"id":            id,
			"name":          name,
			"element":       elementKey,
			"element_name":  elementName,
			"family_id":     nullableIntValue(familyID),
			"family_name":   nullableStringValue(familyName),
			"natural_stars": nullableIntValue(naturalStars),
			"icon_url":      iconURL,
			"has_icon":      iconFilename.Valid,
			"has_stats":     hasStats != 0,
			"updated_at":    updatedAt,
		})
	}
	return map[string]any{
		"total":    total,
		"limit":    limit,
		"offset":   offset,
		"monsters": monsters,
	}, rows.Err()
}

// AdminLookups returns the reference data needed by the admin UI.
func (s *Store) AdminLookups() (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()

	elements := make([]any, 0)
	rows, err := s.db.QueryContext(ctx, `SELECT id, key, name, sort_order FROM elements ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, sortOrder int
		var key, name string
		if err := rows.Scan(&id, &key, &name, &sortOrder); err != nil {
			rows.Close()
			return nil, err
		}
		elements = append(elements, map[string]any{
			"id": id, "key": key, "name": name, "sort_order": sortOrder,
		})
	}
	rows.Close()

	tags, err := s.adminListTagsLocked()
	if err != nil {
		return nil, err
	}
	families, err := s.adminListFamiliesLocked()
	if err != nil {
		return nil, err
	}
	leaderSkills := make([]any, 0)
	rows, err = s.db.QueryContext(ctx, `
		SELECT ls.id, ls.attribute, ls.amount, ls.area,
		       (SELECT COUNT(*) FROM monster_profiles p WHERE p.leader_skill_id = ls.id)
		FROM leader_skills ls
		ORDER BY ls.attribute, ls.amount, ls.area`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			id           int
			attribute    sql.NullString
			amount       sql.NullInt64
			area         sql.NullString
			monsterCount int
		)
		if err := rows.Scan(&id, &attribute, &amount, &area, &monsterCount); err != nil {
			rows.Close()
			return nil, err
		}
		leaderSkills = append(leaderSkills, map[string]any{
			"id": id, "attribute": nullableStringValue(attribute),
			"amount": nullableIntValue(amount), "area": nullableStringValue(area),
			"monster_count": monsterCount,
		})
	}
	rows.Close()

	snapshots := make([]any, 0)
	rows, err = s.db.QueryContext(ctx, `
		SELECT id, slug, label, source, captured_at, is_current
		FROM data_snapshots ORDER BY is_current DESC, id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			id                 int
			slug, label        string
			source, capturedAt sql.NullString
			isCurrent          int
		)
		if err := rows.Scan(&id, &slug, &label, &source, &capturedAt, &isCurrent); err != nil {
			rows.Close()
			return nil, err
		}
		snapshots = append(snapshots, map[string]any{
			"id": id, "slug": slug, "label": label,
			"source": nullableStringValue(source), "captured_at": nullableStringValue(capturedAt),
			"is_current": isCurrent != 0,
		})
	}
	rows.Close()

	counts := map[string]any{}
	for _, table := range []string{
		"monster_profiles", "monster_stat_rows", "nightmare_matchups",
		"monster_assets", "tags", "families",
	} {
		var count int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
			return nil, err
		}
		counts[table] = count
	}

	return map[string]any{
		"elements":      elements,
		"tags":          tags,
		"families":      families,
		"leader_skills": leaderSkills,
		"snapshots":     snapshots,
		"counts":        counts,
	}, nil
}

func (s *Store) adminListTagsLocked() ([]any, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT t.key, t.label, t.category, t.description, t.sort_order,
		       (SELECT COUNT(*) FROM monster_tag_links l WHERE l.tag_key = t.key)
		FROM tags t ORDER BY t.sort_order, t.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]any, 0)
	for rows.Next() {
		var (
			key, label              string
			category, description   sql.NullString
			sortOrder, monsterCount int
		)
		if err := rows.Scan(&key, &label, &category, &description, &sortOrder, &monsterCount); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"key": key, "label": label, "category": nullableStringValue(category),
			"description": nullableStringValue(description), "sort_order": sortOrder,
			"monster_count": monsterCount,
		})
	}
	return out, rows.Err()
}

// AdminListTags returns all tag definitions with usage counts.
func (s *Store) AdminListTags() ([]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.adminListTagsLocked()
}

func (s *Store) adminListFamiliesLocked() ([]any, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT f.id, f.name, f.external_id, f.notes,
		       (SELECT COUNT(*) FROM monster_profiles p WHERE p.family_id = f.id)
		FROM families f ORDER BY f.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]any, 0)
	for rows.Next() {
		var (
			id           int
			name         string
			externalID   sql.NullInt64
			notes        sql.NullString
			monsterCount int
		)
		if err := rows.Scan(&id, &name, &externalID, &notes, &monsterCount); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id": id, "name": name, "external_id": nullableIntValue(externalID),
			"notes": nullableStringValue(notes), "monster_count": monsterCount,
		})
	}
	return out, rows.Err()
}

// AdminListFamilies returns all families with usage counts.
func (s *Store) AdminListFamilies() ([]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.adminListFamiliesLocked()
}

// AdminCreateTag creates a tag definition.
func (s *Store) AdminCreateTag(input TagInput) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := strings.ToLower(strings.TrimSpace(input.Key))
	label := strings.TrimSpace(input.Label)
	if key == "" {
		return nil, adminBadRequest("标签 key 不能为空")
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && r != '_' && r != '-' {
			return nil, adminBadRequest("标签 key 只能包含小写字母、数字、_ 或 -")
		}
	}
	if label == "" {
		return nil, adminBadRequest("标签名称不能为空")
	}
	sortOrder := 0
	if input.SortOrder != nil {
		sortOrder = *input.SortOrder
	}
	now := nowTimestamp()
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO tags (key, label, category, description, sort_order, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		key, label, nullableAny(cleanOptionalString(input.Category)),
		nullableAny(cleanOptionalString(input.Description)), sortOrder, now, now)
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, adminConflict("标签 key 或 label 已存在")
		}
		return nil, err
	}
	if err := s.reloadCatalogLocked(); err != nil {
		return nil, err
	}
	return s.adminTagLocked(key)
}

// AdminUpdateTag updates a tag definition.
func (s *Store) AdminUpdateTag(key string, input TagInput) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	label := strings.TrimSpace(input.Label)
	if label == "" {
		return nil, adminBadRequest("标签名称不能为空")
	}
	var existing int
	err := s.db.QueryRowContext(context.Background(), `SELECT 1 FROM tags WHERE key = ?`, key).Scan(&existing)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, adminNotFound("标签", key)
	}
	if err != nil {
		return nil, err
	}
	sortOrder := 0
	if input.SortOrder != nil {
		sortOrder = *input.SortOrder
	}
	_, err = s.db.ExecContext(context.Background(), `
		UPDATE tags SET label = ?, category = ?, description = ?, sort_order = ?, updated_at = ?
		WHERE key = ?`,
		label, nullableAny(cleanOptionalString(input.Category)),
		nullableAny(cleanOptionalString(input.Description)), sortOrder, nowTimestamp(), key)
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, adminConflict("标签 label 已存在")
		}
		return nil, err
	}
	if err := s.reloadCatalogLocked(); err != nil {
		return nil, err
	}
	return s.adminTagLocked(key)
}

func (s *Store) adminTagLocked(key string) (map[string]any, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT t.key, t.label, t.category, t.description, t.sort_order,
		       (SELECT COUNT(*) FROM monster_tag_links l WHERE l.tag_key = t.key)
		FROM tags t WHERE t.key = ?`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, adminNotFound("标签", key)
	}
	var (
		keyValue, label         string
		category, description   sql.NullString
		sortOrder, monsterCount int
	)
	if err := rows.Scan(&keyValue, &label, &category, &description, &sortOrder, &monsterCount); err != nil {
		return nil, err
	}
	return map[string]any{
		"key": keyValue, "label": label, "category": nullableStringValue(category),
		"description": nullableStringValue(description), "sort_order": sortOrder,
		"monster_count": monsterCount,
	}, rows.Err()
}

// AdminDeleteTag deletes a tag definition; monster links cascade.
func (s *Store) AdminDeleteTag(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.ExecContext(context.Background(), `DELETE FROM tags WHERE key = ?`, key)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return adminNotFound("标签", key)
	}
	return s.reloadCatalogLocked()
}

// AdminCreateFamily creates a family.
func (s *Store) AdminCreateFamily(input FamilyInput) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, adminBadRequest("家族名称不能为空")
	}
	now := nowTimestamp()
	result, err := s.db.ExecContext(context.Background(), `
		INSERT INTO families (name, external_id, notes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`,
		name, nullableAny(input.ExternalID), nullableAny(cleanOptionalString(input.Notes)), now, now)
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, adminConflict("家族名称或 external_id 已存在")
		}
		return nil, err
	}
	id64, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := s.reloadCatalogLocked(); err != nil {
		return nil, err
	}
	return s.adminFamilyLocked(int(id64))
}

// AdminUpdateFamily updates a family.
func (s *Store) AdminUpdateFamily(id int, input FamilyInput) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, adminBadRequest("家族名称不能为空")
	}
	result, err := s.db.ExecContext(context.Background(), `
		UPDATE families SET name = ?, external_id = ?, notes = ?, updated_at = ?
		WHERE id = ?`,
		name, nullableAny(input.ExternalID), nullableAny(cleanOptionalString(input.Notes)),
		nowTimestamp(), id)
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, adminConflict("家族名称或 external_id 已存在")
		}
		return nil, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, adminNotFound("家族", id)
	}
	if err := s.reloadCatalogLocked(); err != nil {
		return nil, err
	}
	return s.adminFamilyLocked(id)
}

func (s *Store) adminFamilyLocked(id int) (map[string]any, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT f.id, f.name, f.external_id, f.notes,
		       (SELECT COUNT(*) FROM monster_profiles p WHERE p.family_id = f.id)
		FROM families f WHERE f.id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, adminNotFound("家族", id)
	}
	var (
		familyID     int
		name         string
		externalID   sql.NullInt64
		notes        sql.NullString
		monsterCount int
	)
	if err := rows.Scan(&familyID, &name, &externalID, &notes, &monsterCount); err != nil {
		return nil, err
	}
	return map[string]any{
		"id": familyID, "name": name, "external_id": nullableIntValue(externalID),
		"notes": nullableStringValue(notes), "monster_count": monsterCount,
	}, rows.Err()
}

// AdminDeleteFamily deletes a family; monsters become uncategorized.
func (s *Store) AdminDeleteFamily(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.ExecContext(context.Background(), `DELETE FROM families WHERE id = ?`, id)
	if err != nil {
		if isForeignKeyError(err) {
			return adminConflict("家族仍被魔灵引用")
		}
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return adminNotFound("家族", id)
	}
	return s.reloadCatalogLocked()
}

// AdminListNightmares lists current-snapshot nightmare rows for a monster.
func (s *Store) AdminListNightmares(monsterID int) ([]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT nm.id, nm.monster_id, nm.opponent1_monster_id, o1.name,
		       nm.opponent2_monster_id, o2.name, nm.win_rate, nm.win_total,
		       nm.pick_total, nm.updated_at
		FROM nightmare_matchups nm
		JOIN data_snapshots ds ON ds.id = nm.snapshot_id AND ds.is_current = 1
		LEFT JOIN monster_profiles o1 ON o1.id = nm.opponent1_monster_id
		LEFT JOIN monster_profiles o2 ON o2.id = nm.opponent2_monster_id
		WHERE nm.monster_id = ?
		ORDER BY nm.pick_total DESC, nm.win_total DESC, nm.id`, monsterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]any, 0)
	for rows.Next() {
		var (
			id                    int
			subjectID, opp1, opp2 int
			opp1Name, opp2Name    sql.NullString
			winRate               sql.NullFloat64
			winTotal, pickTotal   sql.NullInt64
			updatedAt             string
		)
		if err := rows.Scan(&id, &subjectID, &opp1, &opp1Name, &opp2, &opp2Name,
			&winRate, &winTotal, &pickTotal, &updatedAt); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"id":                   id,
			"monster_id":           subjectID,
			"opponent1_monster_id": opp1,
			"opponent1_name":       nullableStringValue(opp1Name),
			"opponent2_monster_id": opp2,
			"opponent2_name":       nullableStringValue(opp2Name),
			"win_rate":             nullableFloatValue(winRate),
			"win_total":            nullableIntValue(winTotal),
			"pick_total":           nullableIntValue(pickTotal),
			"updated_at":           updatedAt,
		})
	}
	return out, rows.Err()
}

func validateNightmareInput(input NightmareInput) error {
	if input.MonsterID <= 0 || input.Opponent1MonsterID <= 0 || input.Opponent2MonsterID <= 0 {
		return adminBadRequest("monster_id、opponent1_monster_id、opponent2_monster_id 必须为正整数")
	}
	if input.Opponent1MonsterID == input.Opponent2MonsterID {
		return adminBadRequest("两个对手不能是同一只魔灵")
	}
	if input.WinRate != nil && (*input.WinRate < 0 || *input.WinRate > 1) {
		return adminBadRequest("win_rate 必须在 0–1 之间")
	}
	if input.WinTotal != nil && *input.WinTotal < 0 {
		return adminBadRequest("win_total 不能为负数")
	}
	if input.PickTotal != nil && *input.PickTotal < 0 {
		return adminBadRequest("pick_total 不能为负数")
	}
	return nil
}

func validateNightmareReferences(ctx context.Context, tx *sql.Tx, input NightmareInput) error {
	for _, id := range []int{input.MonsterID, input.Opponent1MonsterID, input.Opponent2MonsterID} {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM monster_profiles WHERE id = ?`, id).Scan(&exists); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return adminBadRequest("魔灵 %d 不存在", id)
			}
			return err
		}
	}
	return nil
}

// AdminCreateNightmare creates a current-snapshot nightmare matchup.
func (s *Store) AdminCreateNightmare(input NightmareInput) (map[string]any, error) {
	if err := validateNightmareInput(input); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := validateNightmareReferences(ctx, tx, input); err != nil {
		return nil, err
	}
	snapshotID, err := currentSnapshotID(ctx, tx)
	if err != nil {
		return nil, err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO nightmare_matchups (
			snapshot_id, monster_id, opponent1_monster_id, opponent2_monster_id,
			win_rate, win_total, pick_total, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		snapshotID, input.MonsterID, input.Opponent1MonsterID, input.Opponent2MonsterID,
		nullableAny(input.WinRate), nullableAny(input.WinTotal), nullableAny(input.PickTotal),
		nowTimestamp())
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, adminConflict("该魔灵/对手组合已存在")
		}
		return nil, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.reloadCatalogLocked(); err != nil {
		return nil, err
	}
	return s.adminNightmareLocked(int(id))
}

// AdminUpdateNightmare updates a nightmare matchup.
func (s *Store) AdminUpdateNightmare(id int, input NightmareInput) (map[string]any, error) {
	if err := validateNightmareInput(input); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var existing int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM nightmare_matchups WHERE id = ?`, id).Scan(&existing); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, adminNotFound("噩梦对局", id)
		}
		return nil, err
	}
	if err := validateNightmareReferences(ctx, tx, input); err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE nightmare_matchups SET
			monster_id = ?, opponent1_monster_id = ?, opponent2_monster_id = ?,
			win_rate = ?, win_total = ?, pick_total = ?, updated_at = ?
		WHERE id = ?`,
		input.MonsterID, input.Opponent1MonsterID, input.Opponent2MonsterID,
		nullableAny(input.WinRate), nullableAny(input.WinTotal), nullableAny(input.PickTotal),
		nowTimestamp(), id)
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, adminConflict("该魔灵/对手组合已存在")
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.reloadCatalogLocked(); err != nil {
		return nil, err
	}
	return s.adminNightmareLocked(id)
}

// AdminDeleteNightmare deletes a nightmare matchup.
func (s *Store) AdminDeleteNightmare(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.db.ExecContext(context.Background(),
		`DELETE FROM nightmare_matchups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return adminNotFound("噩梦对局", id)
	}
	return s.reloadCatalogLocked()
}

func (s *Store) adminNightmareLocked(id int) (map[string]any, error) {
	rows, err := s.db.QueryContext(context.Background(), `
		SELECT nm.id, nm.monster_id, nm.opponent1_monster_id, o1.name,
		       nm.opponent2_monster_id, o2.name, nm.win_rate, nm.win_total,
		       nm.pick_total, nm.updated_at
		FROM nightmare_matchups nm
		LEFT JOIN monster_profiles o1 ON o1.id = nm.opponent1_monster_id
		LEFT JOIN monster_profiles o2 ON o2.id = nm.opponent2_monster_id
		WHERE nm.id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, adminNotFound("噩梦对局", id)
	}
	var (
		rowID                 int
		subjectID, opp1, opp2 int
		opp1Name, opp2Name    sql.NullString
		winRate               sql.NullFloat64
		winTotal, pickTotal   sql.NullInt64
		updatedAt             string
	)
	if err := rows.Scan(&rowID, &subjectID, &opp1, &opp1Name, &opp2, &opp2Name,
		&winRate, &winTotal, &pickTotal, &updatedAt); err != nil {
		return nil, err
	}
	return map[string]any{
		"id":                   rowID,
		"monster_id":           subjectID,
		"opponent1_monster_id": opp1,
		"opponent1_name":       nullableStringValue(opp1Name),
		"opponent2_monster_id": opp2,
		"opponent2_name":       nullableStringValue(opp2Name),
		"win_rate":             nullableFloatValue(winRate),
		"win_total":            nullableIntValue(winTotal),
		"pick_total":           nullableIntValue(pickTotal),
		"updated_at":           updatedAt,
	}, rows.Err()
}

// AdminSetIcon stores or replaces the primary icon for a monster.
func (s *Store) AdminSetIcon(monsterID int, raw []byte, sourceName string) (map[string]any, error) {
	img, format, err := imgutil.DecodeBytesWithFormat(raw)
	if err != nil {
		return nil, adminBadRequest("图片无效: %v", err)
	}
	ext, mime, ok := imageFormatInfo(format)
	if !ok {
		return nil, adminBadRequest("不支持的图片格式: %s", format)
	}
	filename := fmt.Sprintf("%d%s", monsterID, ext)
	width, height := img.Bounds().Dx(), img.Bounds().Dy()
	sum := sha256.Sum256(raw)
	sha256Value := hex.EncodeToString(sum[:])
	now := nowTimestamp()

	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM monster_profiles WHERE id = ?`, monsterID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, adminNotFound("魔灵", monsterID)
		}
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM monster_assets WHERE monster_id = ? AND role IN ('icon', 'match')`, monsterID); err != nil {
		return nil, err
	}
	var source any
	if trimmed := strings.TrimSpace(sourceName); trimmed != "" {
		source = trimmed
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO monster_assets (
			monster_id, role, filename, source_filename, mime, width, height,
			byte_size, sha256, data, is_primary, sort_order, created_at, updated_at
		) VALUES (?, 'icon', ?, ?, ?, ?, ?, ?, ?, ?, 1, 0, ?, ?)`,
		monsterID, filename, source, mime, width, height, len(raw), sha256Value,
		raw, now, now)
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, adminConflict("图片文件名 %s 已被其他资源占用", filename)
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.rebuildLocked(); err != nil {
		return nil, err
	}
	return s.adminMonsterDetailLocked(monsterID)
}

func imageFormatInfo(format string) (string, string, bool) {
	switch strings.ToLower(format) {
	case "png":
		return ".png", "image/png", true
	case "jpeg":
		return ".jpg", "image/jpeg", true
	case "webp":
		return ".webp", "image/webp", true
	case "gif":
		return ".gif", "image/gif", true
	case "bmp":
		return ".bmp", "image/bmp", true
	case "tiff":
		return ".tiff", "image/tiff", true
	default:
		return "", "", false
	}
}

// AdminDeleteIcon removes the primary icon for a monster.
func (s *Store) AdminDeleteIcon(monsterID int) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM monster_profiles WHERE id = ?`, monsterID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, adminNotFound("魔灵", monsterID)
		}
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM monster_assets WHERE monster_id = ? AND role IN ('icon', 'match')`, monsterID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.rebuildLocked(); err != nil {
		return nil, err
	}
	return s.adminMonsterDetailLocked(monsterID)
}
