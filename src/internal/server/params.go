package server

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/sherry0429/summonerswarwiki/src/internal/store"
)

func parseQueryParams(raw string) url.Values {
	values, _ := url.ParseQuery(raw)
	return values
}

func firstParam(values url.Values, keys ...string) *string {
	for _, key := range keys {
		items, ok := values[key]
		if !ok {
			continue
		}
		if len(items) == 0 {
			empty := ""
			return &empty
		}
		value := items[0]
		return &value
	}
	return nil
}

func parseBoolEmbed(value *string) string {
	if value == nil {
		return "all"
	}
	v := strings.ToLower(strings.TrimSpace(*value))
	switch v {
	case "all", "1", "true", "yes", "on":
		return "all"
	case "none", "0", "false", "no", "off":
		return "none"
	default:
		return "primary"
	}
}

func pythonAtoi(value string) (int, bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return 0, false
	}
	number, err := strconv.Atoi(text)
	if err != nil {
		return 0, false
	}
	return number, true
}

func parseTopK(value *string) int {
	if value == nil {
		return 8
	}
	number, ok := pythonAtoi(*value)
	if !ok {
		return 8
	}
	if number < 1 {
		return 1
	}
	if number > 20 {
		return 20
	}
	return number
}

func parseListLimit(value *string) *int {
	if value == nil || strings.TrimSpace(*value) == "" {
		return nil
	}
	text := strings.ToLower(strings.TrimSpace(*value))
	switch text {
	case "all", "0", "none":
		return nil
	}
	number, ok := pythonAtoi(text)
	if !ok {
		return nil
	}
	if number < 1 {
		number = 1
	}
	if number > 5000 {
		number = 5000
	}
	return &number
}

func parseOffset(value *string) int {
	if value == nil {
		return 0
	}
	number, ok := pythonAtoi(*value)
	if !ok || number < 0 {
		return 0
	}
	return number
}

func parseNightmareLimit(value *string) int {
	if value == nil || strings.TrimSpace(*value) == "" {
		return 3
	}
	text := strings.ToLower(strings.TrimSpace(*value))
	switch text {
	case "all", "0", "none":
		return 0
	}
	number, ok := pythonAtoi(text)
	if !ok {
		return 3
	}
	if number < 1 {
		return 0
	}
	if number > 100 {
		return 100
	}
	return number
}

func parseCSV(value *string) []string {
	out := []string{}
	if value == nil {
		return out
	}
	for _, part := range strings.Split(*value, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func searchRequestFromValues(values url.Values) store.SearchRequest {
	imageBase64 := firstParam(values, "image_base64", "image", "base64")
	if imageBase64 != nil && *imageBase64 != "" {
		value := strings.ReplaceAll(*imageBase64, " ", "+")
		imageBase64 = &value
	}
	monsterID := firstParam(values, "monster_id", "id")
	name := firstParam(values, "name", "q", "query", "monster_name")
	embed := parseBoolEmbed(firstParam(values, "embed_images"))
	topK := parseTopK(firstParam(values, "top_k"))
	nightmareLimit := parseNightmareLimit(firstParam(values, "nightmare_limit", "nightmare_top"))
	return store.SearchRequest{
		ImageBase64:    imageBase64,
		MonsterID:      monsterID,
		Name:           name,
		Embed:          embed,
		TopK:           topK,
		NightmareLimit: nightmareLimit,
	}
}

func presentAlias(data map[string]any, keys ...string) (any, bool) {
	for _, key := range keys {
		value, ok := data[key]
		if ok {
			return value, true
		}
	}
	return nil, false
}

func truthyAlias(data map[string]any, keys ...string) (any, bool) {
	for _, key := range keys {
		value, ok := data[key]
		if ok && pyTruthy(value) {
			return value, true
		}
	}
	return nil, false
}

func stringPtrFromValue(value any) *string {
	if value == nil {
		return nil
	}
	text := pyString(value)
	return &text
}

func searchRequestFromJSON(data map[string]any) store.SearchRequest {
	var req store.SearchRequest
	if value, ok := truthyAlias(data, "image_base64", "image", "base64"); ok {
		req.ImageBase64 = stringPtrFromValue(value)
	}
	if value, ok := presentAlias(data, "monster_id", "id"); ok && value != nil {
		req.MonsterID = stringPtrFromValue(value)
	}
	if value, ok := presentAlias(data, "name", "q", "query", "monster_name"); ok && value != nil {
		req.Name = stringPtrFromValue(value)
	}
	if value, ok := data["embed_images"]; ok && value != nil {
		text := pyString(value)
		req.Embed = parseBoolEmbed(&text)
	} else {
		req.Embed = parseBoolEmbed(nil)
	}
	if value, ok := data["top_k"]; ok && value != nil {
		text := pyString(value)
		req.TopK = parseTopK(&text)
	} else {
		req.TopK = parseTopK(nil)
	}
	var nightmareValue any
	nightmareFound := false
	if value, ok := data["nightmare_limit"]; ok {
		nightmareValue, nightmareFound = value, true
	} else if value, ok := data["nightmare_top"]; ok {
		nightmareValue, nightmareFound = value, true
	}
	if nightmareFound && nightmareValue != nil {
		text := pyString(nightmareValue)
		req.NightmareLimit = parseNightmareLimit(&text)
	} else {
		req.NightmareLimit = parseNightmareLimit(nil)
	}
	return req
}

func listOptionsFromValues(values url.Values) store.ListOptions {
	elements := make([]string, 0)
	for _, key := range []string{"element", "elements", "el"} {
		elements = append(elements, parseCSV(firstParam(values, key))...)
	}
	stars := make([]string, 0)
	for _, key := range []string{"stars", "star", "natural_stars"} {
		stars = append(stars, parseCSV(firstParam(values, key))...)
	}
	tags := make([]string, 0)
	for _, key := range []string{"tag", "tags"} {
		tags = append(tags, parseCSV(firstParam(values, key))...)
	}
	query := firstParam(values, "q", "name", "query")
	sortField := "stars"
	if value := firstParam(values, "sort"); value != nil {
		sortField = *value
	}
	orderRaw := "desc"
	if value := firstParam(values, "order"); value != nil {
		orderRaw = *value
	}
	order := "desc"
	if strings.ToLower(strings.TrimSpace(orderRaw)) == "asc" {
		order = "asc"
	}
	return store.ListOptions{
		Elements: elements,
		Stars:    stars,
		Tags:     tags,
		Query:    query,
		Sort:     sortField,
		Order:    order,
		Limit:    parseListLimit(firstParam(values, "limit")),
		Offset:   parseOffset(firstParam(values, "offset")),
	}
}

func pyTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		number, err := v.Float64()
		if err != nil {
			return true
		}
		return number != 0
	case float64:
		return v != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return true
	}
}

func pyString(value any) string {
	switch v := value.(type) {
	case nil:
		return "None"
	case string:
		return v
	case bool:
		if v {
			return "True"
		}
		return "False"
	case json.Number:
		return v.String()
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}
