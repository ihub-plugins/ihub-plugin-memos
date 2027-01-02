package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	kit "ihub-plugin-memos/kit"
)

func main() {
	if err := kit.Run("memos", newMux()); err != nil {
		log.Fatal(err)
	}
}

func newMux() *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) {
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok": true,
			"settings": map[string]any{
				"ui_language": kit.ConfiguredLocale(),
			},
		})
	})

	mux.HandleFunc("GET /api/memos/config", func(w http.ResponseWriter, r *http.Request) {
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"config": configSummary(),
		})
	})

	mux.HandleFunc("POST /api/memos/config", func(w http.ResponseWriter, r *http.Request) {
		locale := kit.Locale(r)
		body, ok := decodeBodyObject(r, "instance", "token")
		if !ok {
			writeValidationError(w)
			return
		}
		instance, _ := body["instance"].(string)
		token, _ := body["token"].(string)
		cfg, err := saveAuth(instance, token, locale)
		if err != nil {
			writeError(w, err)
			return
		}
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"config": cfg,
		})
	})

	mux.HandleFunc("POST /api/memos/config/test", func(w http.ResponseWriter, r *http.Request) {
		locale := kit.Locale(r)
		body, ok := decodeOptionalBodyObject(r, "instance", "token")
		if !ok {
			writeValidationError(w)
			return
		}
		rawInstance, _ := body["instance"].(string)
		rawToken, _ := body["token"].(string)
		instance, token, err := resolveTestCredentials(rawInstance, rawToken, locale)
		if err != nil {
			writeError(w, err)
			return
		}
		latencyMS, te := testConnection(instance, token, locale)
		if te != nil {
			writeError(w, te)
			return
		}
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"instance":   instance,
			"latency_ms": latencyMS,
		})
	})

	mux.HandleFunc("GET /api/memos", func(w http.ResponseWriter, r *http.Request) {
		locale := kit.Locale(r)
		q := r.URL.Query()
		day := "today"
		if vals, present := q["day"]; present {
			day = ""
			if len(vals) > 0 {
				day = vals[len(vals)-1]
			}
		}
		limit := 100
		if vals, present := q["limit"]; present {
			raw := ""
			if len(vals) > 0 {
				raw = vals[len(vals)-1]
			}
			v, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || v < 1 || v > 500 {
				writeValidationError(w)
				return
			}
			limit = v
		}

		items, totalFetched, te := listMemos(day, locale)
		if te != nil {
			writeError(w, te)
			return
		}
		count := len(items)
		shown := items
		if limit < len(shown) {
			shown = items[:limit]
		}
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"day":           day,
			"count":         count,
			"total_fetched": totalFetched,
			"items":         shown,
			"text":          memosListCLIText(shown, day, count, totalFetched, locale),
		})
	})

	mux.HandleFunc("POST /api/memos", func(w http.ResponseWriter, r *http.Request) {
		locale := kit.Locale(r)
		body, ok := decodeBodyObject(r, "content")
		if !ok {
			writeValidationError(w)
			return
		}
		content, _ := body["content"].(string)
		memo, te := createMemo(content, locale)
		if te != nil {
			writeError(w, te)
			return
		}
		kit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"memo": memo,
			"text": memoCreatedCLIText(content, locale),
		})
	})

	mux.HandleFunc("GET /api/memos/assets/{name}", servePanelAsset)

	return mux
}

func writeError(w http.ResponseWriter, err error) {
	if te, ok := err.(*toolError); ok {
		kit.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": te.message,
			"hint":  te.hint,
		})
		return
	}
	kit.WriteJSON(w, http.StatusInternalServerError, map[string]any{
		"ok":    false,
		"error": err.Error(),
		"hint":  "",
	})
}

func writeValidationError(w http.ResponseWriter) {
	kit.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
		"detail": "invalid request parameters",
	})
}

// decodeBodyObject requires a JSON object with string values for requiredKeys (Pydantic str parity).
func decodeBodyObject(r *http.Request, requiredKeys ...string) (map[string]any, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return nil, false
	}
	for _, k := range requiredKeys {
		v, exists := m[k]
		if !exists {
			return nil, false
		}
		if _, isStr := v.(string); !isStr {
			return nil, false
		}
	}
	return m, true
}

// decodeOptionalBodyObject decodes a JSON object (or empty body) where any present optionalKeys must be strings.
func decodeOptionalBodyObject(r *http.Request, optionalKeys ...string) (map[string]any, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return nil, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]any{}, true
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil || m == nil {
		return nil, false
	}
	for _, k := range optionalKeys {
		if v, exists := m[k]; exists && v != nil {
			if _, isStr := v.(string); !isStr {
				return nil, false
			}
		}
	}
	return m, true
}

func testConnection(instance, token, locale string) (int64, *toolError) {
	started := time.Now()
	req, err := http.NewRequest(http.MethodGet, instance+"/api/memos?pageSize=1", nil)
	if err != nil {
		return 0, &toolError{
			message: tr(locale, "err.request_failed", map[string]any{"reason": err.Error()}),
			hint:    tr(locale, "err.hint.check_instance", nil),
		}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, &toolError{
			message: tr(locale, "err.request_failed", map[string]any{"reason": err.Error()}),
			hint:    tr(locale, "err.hint.check_instance", nil),
		}
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		hint := tr(locale, "err.hint.network_or_token", nil)
		if len(rawResp) > 0 {
			runes := []rune(strings.TrimSpace(string(rawResp)))
			if len(runes) > 200 {
				runes = runes[:200]
			}
			if len(runes) > 0 {
				hint = string(runes)
			}
		}
		return 0, &toolError{
			message: tr(locale, "err.test_failed", map[string]any{"status": resp.StatusCode}),
			hint:    hint,
		}
	}

	var parsed any
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return 0, &toolError{
			message: tr(locale, "err.invalid_json", nil),
			hint:    tr(locale, "err.hint.check_instance", nil),
		}
	}
	return time.Since(started).Milliseconds(), nil
}

func pyTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

func pyStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	default:
		return fmt.Sprint(x)
	}
}

func firstTruthy(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && pyTruthy(v) {
			return v
		}
	}
	return ""
}

func normalizeContentLine(content string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(content, "\n", " ")), " ")
}

// parseMemoDatetime mirrors _parse_memo_datetime: naive timestamps are treated as UTC,
// aware timestamps keep their offset, and both are converted to local time.
func parseMemoDatetime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	if strings.HasSuffix(s, "Z") {
		s = s[:len(s)-1] + "+00:00"
	}

	awareLayouts := []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05.999999999-0700",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999-0700",
		"2006-01-02T15:04Z07:00",
	}
	for _, layout := range awareLayouts {
		if dt, err := time.Parse(layout, s); err == nil {
			return dt.In(time.Local), true
		}
	}

	naiveLayouts := []string{
		"2006-01-02T15:04:05.999999999",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range naiveLayouts {
		if dt, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return dt.In(time.Local), true
		}
	}
	return time.Time{}, false
}

func targetDate(day string) (*time.Time, error) {
	now := time.Now()
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch day {
	case "today":
		t := today
		return &t, nil
	case "yesterday":
		t := today.AddDate(0, 0, -1)
		return &t, nil
	case "all":
		return nil, nil
	}
	parsed, err := time.ParseInLocation("2006-1-2", day, time.Local)
	if err != nil {
		return nil, err
	}
	t := parsed
	return &t, nil
}

func sameLocalDate(t time.Time, target time.Time) bool {
	ly, lm, ld := t.In(time.Local).Date()
	ty, tm, td := target.Date()
	return ly == ty && lm == tm && ld == td
}

func fetchAllMemos(instance, token string) ([]map[string]any, error) {
	urlBase := instance + "/api/memos"
	client := &http.Client{Timeout: 20 * time.Second}
	allMemos := make([]map[string]any, 0)
	pageToken := ""

	for {
		vals := url.Values{"pageSize": {"200"}}
		if pageToken != "" {
			vals.Set("pageToken", pageToken)
		}
		req, err := http.NewRequest(http.MethodGet, urlBase+"?"+vals.Encode(), nil)
		if err != nil {
			return nil, fmt.Errorf("Failed to connect to memos API: %v", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("Failed to connect to memos API: %v", err)
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("Failed to connect to memos API: %v", readErr)
		}
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("Failed to list memos. Status: %d\n%s", resp.StatusCode, string(body))
		}

		var data any
		if err := json.Unmarshal(body, &data); err != nil {
			return nil, errors.New("Failed to parse memos API response as JSON.")
		}
		switch d := data.(type) {
		case []any:
			for _, item := range d {
				if m, ok := item.(map[string]any); ok {
					allMemos = append(allMemos, m)
				}
			}
			return allMemos, nil
		case map[string]any:
			if pageItems, ok := d["memos"].([]any); ok {
				for _, item := range pageItems {
					if m, ok := item.(map[string]any); ok {
						allMemos = append(allMemos, m)
					}
				}
			}
			next := ""
			if rawNext, ok := d["nextPageToken"]; ok && pyTruthy(rawNext) {
				next = pyStr(rawNext)
			}
			if next == "" {
				return allMemos, nil
			}
			pageToken = next
		default:
			return nil, errors.New("Unexpected memos API response format.")
		}
	}
}

func listMemos(day, locale string) ([]map[string]any, int, *toolError) {
	instance, token, _ := getCredentials()
	if instance == "" || token == "" {
		return nil, 0, &toolError{
			message: tr(locale, "err.not_configured", nil),
			hint:    tr(locale, "err.hint.configure", nil),
		}
	}

	target, err := targetDate(day)
	if err != nil {
		return nil, 0, &toolError{
			message: tr(locale, "err.bad_day", map[string]any{"day": day}),
			hint:    tr(locale, "err.hint.day", nil),
		}
	}

	memos, fetchErr := fetchAllMemos(instance, token)
	if fetchErr != nil {
		return nil, 0, &toolError{
			message: fetchErr.Error(),
			hint:    tr(locale, "err.hint.check_instance", nil),
		}
	}

	items := make([]map[string]any, 0)
	for _, memo := range memos {
		created, ok := parseMemoDatetime(pyStrOrEmpty(memo, "createTime"))
		if !ok {
			continue
		}
		if target != nil && !sameLocalDate(created, *target) {
			continue
		}
		content := ""
		if v, exists := memo["content"]; exists {
			content = pyStr(v)
		}
		visibility := any("")
		if v, exists := memo["visibility"]; exists {
			visibility = v
		}
		tags := any([]any{})
		if v, exists := memo["tags"]; exists && pyTruthy(v) {
			tags = v
		}
		items = append(items, map[string]any{
			"id":         firstTruthy(memo, "name", "id"),
			"time":       created.Format("2006-01-02 15:04:05"),
			"content":    content,
			"preview":    normalizeContentLine(content),
			"visibility": visibility,
			"tags":       tags,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		return items[i]["time"].(string) > items[j]["time"].(string)
	})

	return items, len(memos), nil
}

func pyStrOrEmpty(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	return pyStr(v)
}

func createMemo(rawContent, locale string) (map[string]any, *toolError) {
	content := strings.TrimSpace(rawContent)
	if content == "" {
		return nil, &toolError{message: tr(locale, "err.empty_content", nil)}
	}

	instance, token, _ := getCredentials()
	if instance == "" || token == "" {
		return nil, &toolError{
			message: tr(locale, "err.not_configured", nil),
			hint:    tr(locale, "err.hint.configure", nil),
		}
	}

	var payloadBuf bytes.Buffer
	enc := json.NewEncoder(&payloadBuf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"content": content, "visibility": "PRIVATE"})

	req, err := http.NewRequest(http.MethodPost, instance+"/api/memos", &payloadBuf)
	if err != nil {
		return nil, &toolError{message: tr(locale, "err.request_failed", map[string]any{"reason": err.Error()})}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &toolError{message: tr(locale, "err.request_failed", map[string]any{"reason": err.Error()})}
	}
	defer func() { _ = resp.Body.Close() }()

	rawResp, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		hint := tr(locale, "err.hint.network_or_token", nil)
		if len(rawResp) > 0 {
			runes := []rune(string(rawResp))
			if len(runes) > 200 {
				runes = runes[:200]
			}
			hint = string(runes)
		}
		return nil, &toolError{
			message: tr(locale, "err.create_failed", map[string]any{"status": resp.StatusCode}),
			hint:    hint,
		}
	}

	data := map[string]any{}
	_ = json.Unmarshal(rawResp, &data)
	return map[string]any{
		"id":      firstTruthy(data, "name", "id"),
		"content": content,
		"time":    createTimeValue(data),
	}, nil
}

func createTimeValue(data map[string]any) any {
	if v, ok := data["createTime"]; ok {
		return v
	}
	return ""
}

func servePanelAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" || name == "." || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		kit.WriteJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	pluginDir := strings.TrimSpace(os.Getenv("IHUB_PLUGIN_DIR"))
	if pluginDir == "" {
		pluginDir = "."
	}
	full := filepath.Join(pluginDir, "panel", name)
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		kit.WriteJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		kit.WriteJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}

	ctype := assetMIMEType(filepath.Ext(name))
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func assetMIMEType(ext string) string {
	switch strings.ToLower(ext) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	}
	if t := mime.TypeByExtension(strings.ToLower(ext)); t != "" {
		return t
	}
	return "application/octet-stream"
}
