package store

import "strings"

const (
	// NightmareDefaultLimit is the default number of nightmare duos returned.
	NightmareDefaultLimit = 3
)

var elementNames = map[string]string{
	"water": "Water",
	"fire":  "Fire",
	"wind":  "Wind",
	"light": "Light",
	"dark":  "Dark",
}

var listSortFields = map[string]string{
	"stars":         "natural_stars",
	"natural_stars": "natural_stars",
	"hp":            "base_hp",
	"health":        "base_hp",
	"defense":       "base_defense",
	"def":           "base_defense",
	"speed":         "base_speed",
	"spd":           "base_speed",
	"attack":        "base_attack",
	"atk":           "base_attack",
	"crit":          "crit_rate",
	"crit_rate":     "crit_rate",
	"name":          "name",
	"id":            "id",
	"monster_id":    "id",
}

func normalizeElement(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// elementName mirrors the Python helper: known lowercase names are title-cased,
// any other non-empty value is returned trimmed.
func elementName(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	trimmed := strings.TrimSpace(*value)
	if mapped, ok := elementNames[strings.ToLower(trimmed)]; ok {
		return &mapped
	}
	return &trimmed
}
