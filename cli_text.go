package main

import (
	"strings"
	"unicode/utf8"
)

// cli_text.go renders human-readable CLI text alongside the HTTP JSON payload.

func memosDayLabel(day, locale string) string {
	switch strings.ToLower(strings.TrimSpace(day)) {
	case "", "today":
		return tr(locale, "cli.text.day_today", nil)
	case "yesterday":
		return tr(locale, "cli.text.day_yesterday", nil)
	case "all":
		return tr(locale, "cli.text.day_all", nil)
	default:
		return day
	}
}

func memosTagsText(v any) string {
	var tags []string
	switch raw := v.(type) {
	case []string:
		tags = append(tags, raw...)
	case []any:
		for _, item := range raw {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				tags = append(tags, strings.TrimSpace(s))
			}
		}
	}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		out = append(out, "#"+strings.TrimPrefix(t, "#"))
	}
	return strings.Join(out, " ")
}

func memosListCLIText(items []map[string]any, day string, count, totalFetched int, locale string) string {
	label := memosDayLabel(day, locale)
	if count == 0 {
		if strings.EqualFold(strings.TrimSpace(day), "all") {
			return tr(locale, "cli.text.empty_all", nil)
		}
		return tr(locale, "cli.text.empty", map[string]any{"day": label})
	}
	var b strings.Builder
	b.WriteString(tr(locale, "cli.text.header", map[string]any{"day": label, "count": count}) + "\n")
	for _, item := range items {
		timeStr, _ := item["time"].(string)
		shortTime := timeStr
		if len(timeStr) >= 16 {
			shortTime = timeStr[5:16] // "MM-DD HH:MM"
		}
		preview, _ := item["preview"].(string)
		if preview == "" {
			if content, ok := item["content"].(string); ok {
				preview = strings.Join(strings.Fields(content), " ")
			}
		}
		if r := []rune(preview); utf8.RuneCountInString(preview) > 90 && len(r) > 90 {
			preview = string(r[:90]) + "…"
		}
		line := "  " + shortTime + "  " + preview
		if tags := memosTagsText(item["tags"]); tags != "" {
			line += "  " + tags
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func memoCreatedCLIText(content string, locale string) string {
	preview := strings.Join(strings.Fields(content), " ")
	r := []rune(preview)
	if len(r) > 80 {
		preview = string(r[:80]) + "…"
	}
	return tr(locale, "cli.text.created", map[string]any{"preview": preview})
}
