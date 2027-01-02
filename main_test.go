package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kit "ihub-plugin-memos/kit"
)

func setupTempConfig(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("IHUB_CONFIG_DIR", dir)
	t.Setenv("IHUB_SETTINGS_FILE", "")
	return dir
}

func doReq(h http.Handler, method, target, body string, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var parsed map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &parsed)
	return rec, parsed
}

func writeTestEnv(t *testing.T, dir, instance, token string) {
	t.Helper()
	content := fmt.Sprintf("OTHER_KEY=preserve-me\n%s=%s\n%s=%s\n", instanceKey, instance, tokenKey, token)
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsAndUnconfigured(t *testing.T) {
	dir := setupTempConfig(t)
	h := newMux()

	rec, body := doReq(h, http.MethodGet, "/api/settings", "", nil)
	if rec.Code != http.StatusOK || body["ok"] != true {
		t.Fatalf("settings status=%d body=%v", rec.Code, body)
	}
	settings := body["settings"].(map[string]any)
	if settings["ui_language"] != kit.ConfiguredLocale() {
		t.Fatalf("ui_language=%v want %s", settings["ui_language"], kit.ConfiguredLocale())
	}

	rec, body = doReq(h, http.MethodGet, "/api/memos/config", "", nil)
	cfg := body["config"].(map[string]any)
	if rec.Code != http.StatusOK || body["ok"] != true || cfg["configured"] != false || cfg["token_set"] != false || cfg["instance"] != "" {
		t.Fatalf("unconfigured summary mismatch: %v", body)
	}
	if cfg["config_path"] != filepath.Join(dir, ".env") {
		t.Fatalf("config_path=%v", cfg["config_path"])
	}

	rec, body = doReq(h, http.MethodGet, "/api/memos", "", map[string]string{"X-IHub-Locale": "en"})
	if rec.Code != http.StatusBadRequest || body["ok"] != false || body["error"] != catEN["err.not_configured"] || body["hint"] != catEN["err.hint.configure"] {
		t.Fatalf("unconfigured list response: code=%d body=%v", rec.Code, body)
	}

	rec, body = doReq(h, http.MethodGet, "/api/memos?day=bogus", "", map[string]string{"X-IHub-Locale": "zh-CN"})
	if rec.Code != http.StatusBadRequest || body["error"] != catZH["err.not_configured"] {
		t.Fatalf("unconfigured check must precede day validation: code=%d body=%v", rec.Code, body)
	}

	// Empty content check precedes configured check on POST.
	rec, body = doReq(h, http.MethodPost, "/api/memos", `{"content":"   "}`, map[string]string{"X-IHub-Locale": "en"})
	if rec.Code != http.StatusBadRequest || body["error"] != catEN["err.empty_content"] || body["hint"] != "" {
		t.Fatalf("empty content response: code=%d body=%v", rec.Code, body)
	}

	rec, _ = doReq(h, http.MethodPost, "/api/memos", `{"content":"hi"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unconfigured create should be 400, got %d", rec.Code)
	}

	// Schema validation -> 422.
	rec, _ = doReq(h, http.MethodPost, "/api/memos", `{"content":123}`, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("non-string content expected 422, got %d", rec.Code)
	}
	rec, _ = doReq(h, http.MethodPost, "/api/memos/config", `{}`, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing config fields expected 422, got %d", rec.Code)
	}
}

func TestSaveAndGetConfig(t *testing.T) {
	dir := setupTempConfig(t)
	h := newMux()

	// Seed an unrelated key that must survive.
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("KEEP=1\n# comment\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec, body := doReq(h, http.MethodPost, "/api/memos/config", `{"instance":"ftp://x","token":"tok"}`, map[string]string{"X-IHub-Locale": "en"})
	if rec.Code != http.StatusBadRequest || body["error"] != catEN["err.need_scheme"] {
		t.Fatalf("need_scheme: code=%d body=%v", rec.Code, body)
	}
	rec, body = doReq(h, http.MethodPost, "/api/memos/config", `{"instance":"http://localhost:5230/","token":"  "}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("need_both expected 400, got %d", rec.Code)
	}

	const secretToken = "memos_pat_test_secret_token_999"
	rec, raw := doReqRaw(h, http.MethodPost, "/api/memos/config", `{"instance":"http://127.0.0.1:5230///","token":" `+secretToken+` "}`)
	if rec.Code != http.StatusOK || raw["ok"] != true {
		t.Fatalf("save config failed: %d %v", rec.Code, raw)
	}
	cfg := raw["config"].(map[string]any)
	if cfg["configured"] != true || cfg["instance"] != "http://127.0.0.1:5230" || cfg["config_path"] != filepath.Join(dir, ".env") {
		t.Fatalf("saved config fields mismatch: %v", cfg)
	}
	if _, hasTokenSet := cfg["token_set"]; hasTokenSet {
		t.Fatalf("save_auth response should not include token_set: %v", cfg)
	}
	if strings.Contains(rec.Body.String(), secretToken) {
		t.Fatal("token leaked in save response")
	}

	saved, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(saved)
	if !strings.Contains(text, "KEEP=1\n") || !strings.Contains(text, instanceKey+"=http://127.0.0.1:5230\n") || !strings.Contains(text, tokenKey+"="+secretToken+"\n") {
		t.Fatalf(".env contents wrong: %q", text)
	}

	rec, raw = doReqRaw(h, http.MethodGet, "/api/memos/config", "")
	cfg = raw["config"].(map[string]any)
	if cfg["configured"] != true || cfg["token_set"] != true || cfg["instance"] != "http://127.0.0.1:5230" {
		t.Fatalf("post-save summary wrong: %v", cfg)
	}
	if strings.Contains(rec.Body.String(), secretToken) {
		t.Fatal("token leaked in summary response")
	}

	// Updating only instance while leaving token blank preserves the existing token.
	rec, raw = doReqRaw(h, http.MethodPost, "/api/memos/config", `{"instance":"https://memos.example.com/","token":""}`)
	if rec.Code != http.StatusOK || raw["ok"] != true {
		t.Fatalf("instance-only update failed: %d %v", rec.Code, raw)
	}
	if strings.Contains(rec.Body.String(), secretToken) {
		t.Fatal("token leaked in instance-only update response")
	}
	saved, err = os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), instanceKey+"=https://memos.example.com\n") || !strings.Contains(string(saved), tokenKey+"="+secretToken+"\n") {
		t.Fatalf("existing token should be preserved: %q", string(saved))
	}
	if info, statErr := os.Stat(filepath.Join(dir, ".env")); statErr != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf(".env should have 0600 perms, got err=%v mode=%v", statErr, info.Mode().Perm())
	}
}

func TestConfigTestEndpoint(t *testing.T) {
	dir := setupTempConfig(t)
	h := newMux()

	// Unconfigured & empty body -> 400.
	rec, body := doReqRaw(h, http.MethodPost, "/api/memos/config/test", `{}`)
	if rec.Code != http.StatusBadRequest || body["error"] != catEN["err.need_both"] {
		t.Fatalf("expected need_both, got %d %v", rec.Code, body)
	}

	// Non-string field -> 422.
	rec, _ = doReqRaw(h, http.MethodPost, "/api/memos/config/test", `{"instance":123}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for non-string instance, got %d", rec.Code)
	}

	var gotAuth string
	var statusCode = http.StatusOK
	var respPayload = `{"memos":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(statusCode)
		_, _ = io.WriteString(w, respPayload)
	}))
	defer srv.Close()

	// Test with explicit unsaved credentials.
	rec, body = doReqRaw(h, http.MethodPost, "/api/memos/config/test", fmt.Sprintf(`{"instance":%q,"token":"fresh-tok"}`, srv.URL+"/"))
	if rec.Code != http.StatusOK || body["ok"] != true || body["instance"] != srv.URL {
		t.Fatalf("explicit test failed: %d %v", rec.Code, body)
	}
	if gotAuth != "Bearer fresh-tok" {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if strings.Contains(rec.Body.String(), "fresh-tok") {
		t.Fatal("token leaked in test response")
	}

	// Fallback to saved credentials when omitted.
	writeTestEnv(t, dir, srv.URL, "saved-tok")
	rec, body = doReqRaw(h, http.MethodPost, "/api/memos/config/test", `{"instance":"","token":""}`)
	if rec.Code != http.StatusOK || body["ok"] != true || gotAuth != "Bearer saved-tok" {
		t.Fatalf("saved-fallback test failed: %d %v auth=%q", rec.Code, body, gotAuth)
	}

	// Upstream 401 -> 400 with localized message.
	statusCode = http.StatusUnauthorized
	respPayload = "invalid token"
	rec, body = doReq(h, http.MethodPost, "/api/memos/config/test", `{}`, map[string]string{"X-IHub-Locale": "zh-CN"})
	if rec.Code != http.StatusBadRequest || body["ok"] != false || !strings.Contains(body["error"].(string), "401") || body["hint"] != "invalid token" {
		t.Fatalf("401 test response mismatch: %d %v", rec.Code, body)
	}

	// Invalid JSON upstream -> 400.
	statusCode = http.StatusOK
	respPayload = "<html>oops</html>"
	rec, body = doReqRaw(h, http.MethodPost, "/api/memos/config/test", `{}`)
	if rec.Code != http.StatusBadRequest || body["error"] != catEN["err.invalid_json"] {
		t.Fatalf("invalid json test response mismatch: %d %v", rec.Code, body)
	}
}

func doReqRaw(h http.Handler, method, target, body string) (*httptest.ResponseRecorder, map[string]any) {
	return doReq(h, method, target, body, map[string]string{"X-IHub-Locale": "en"})
}

func TestListMemosWithMockBackend(t *testing.T) {
	dir := setupTempConfig(t)

	now := time.Now().In(time.Local)
	todayEarly := time.Date(now.Year(), now.Month(), now.Day(), 8, 5, 0, 0, time.Local)
	todayLate := todayEarly.Add(3 * time.Hour)
	yesterdayNoon := todayEarly.AddDate(0, 0, -1).Add(4 * time.Hour)
	dayBefore := todayEarly.AddDate(0, 0, -2)

	var gotAuth []string
	var gotPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
		gotPaths = append(gotPaths, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("pageToken") {
		case "":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"memos": []any{
					map[string]any{
						"name": "memos/1", "createTime": todayEarly.UTC().Format(time.RFC3339),
						"content": "  first\n  line\twith  spaces ", "visibility": "PRIVATE", "tags": []any{"go", "daily"},
					},
					map[string]any{
						"name": "memos/2", "createTime": todayLate.UTC().Format(time.RFC3339Nano),
						"content": "newest today", "visibility": "PUBLIC",
					},
					map[string]any{
						"id": float64(77), "name": "", "createTime": yesterdayNoon.UTC().Format(time.RFC3339),
						"content": "yesterday note", "tags": []any{},
					},
					"not-a-dict-item",
				},
				"nextPageToken": "page 2",
			})
		case "page 2":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"memos": []any{
					map[string]any{"name": "memos/3", "createTime": todayEarly.Add(time.Minute).UTC().Format("2006-01-02T15:04:05Z07:00"), "content": "third today"},
					map[string]any{"name": "memos/badtime", "createTime": "not-a-date", "content": "skip me"},
					map[string]any{"name": "memos/nocreatetime", "content": "no time"},
					map[string]any{"name": "memos/old", "createTime": dayBefore.UTC().Format(time.RFC3339), "content": "older"},
				},
			})
		default:
			t.Errorf("unexpected pageToken %q", r.URL.Query().Get("pageToken"))
		}
	}))
	defer srv.Close()

	writeTestEnv(t, dir, srv.URL+"/", "tok123")

	h := newMux()
	rec, body := doReqRaw(h, http.MethodGet, "/api/memos?day=today&limit=2", "")
	if rec.Code != http.StatusOK || body["ok"] != true {
		t.Fatalf("list failed: code=%d body=%v", rec.Code, body)
	}
	// Filtered items on today = memos/2, memos/3, memos/1 (3 total), sliced by limit=2.
	if body["count"].(float64) != 3 || body["total_fetched"].(float64) != 7 {
		t.Fatalf("count/total_fetched mismatch: %v", body)
	}
	if body["day"] != "today" {
		t.Fatalf("day=%v", body["day"])
	}
	items := body["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("expected 2 items after limit, got %d", len(items))
	}
	it0 := items[0].(map[string]any)
	if it0["id"] != "memos/2" || it0["content"] != "newest today" || it0["visibility"] != "PUBLIC" {
		t.Fatalf("item 0 wrong: %v", it0)
	}
	if it0["time"] != todayLate.Format("2006-01-02 15:04:05") {
		t.Fatalf("item 0 time=%v want %s", it0["time"], todayLate.Format("2006-01-02 15:04:05"))
	}
	itTags, ok := it0["tags"].([]any)
	if !ok || len(itTags) != 0 {
		t.Fatalf("missing tags should encode as [], got %T %v", it0["tags"], it0["tags"])
	}
	it1 := items[1].(map[string]any)
	if it1["id"] != "memos/3" {
		t.Fatalf("sort order wrong, item 1=%v", it1)
	}

	// Default limit (no query params) and full today list: check preview/tags/id fallback.
	rec, body = doReqRaw(h, http.MethodGet, "/api/memos", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("default list code=%d", rec.Code)
	}
	items = body["items"].([]any)
	if len(items) != 3 || body["count"].(float64) != 3 {
		t.Fatalf("expected 3 today items, got %v", body)
	}
	last := items[2].(map[string]any)
	if last["preview"] != "first line with spaces" {
		t.Fatalf("preview normalization failed: %v", last["preview"])
	}
	if len(last["tags"].([]any)) != 2 {
		t.Fatalf("tags mismatch: %v", last["tags"])
	}

	// yesterday, specific date, all
	_, body = doReqRaw(h, http.MethodGet, "/api/memos?day=yesterday", "")
	if len(body["items"].([]any)) != 1 || body["items"].([]any)[0].(map[string]any)["id"] != float64(77) {
		t.Fatalf("yesterday filter wrong: %v", body)
	}

	ymd := dayBefore.Format("2006-01-02")
	_, body = doReqRaw(h, http.MethodGet, "/api/memos?day="+ymd, "")
	if len(body["items"].([]any)) != 1 {
		t.Fatalf("YYYY-MM-DD filter wrong: %v", body)
	}

	_, body = doReqRaw(h, http.MethodGet, "/api/memos?day=all&limit=500", "")
	if body["count"].(float64) != 5 || len(body["items"].([]any)) != 5 {
		t.Fatalf("day=all filter wrong: %v", body)
	}

	// Pagination and auth header verified by mock.
	if len(gotAuth) < 2 || gotAuth[0] != "Bearer tok123" {
		t.Fatalf("auth header wrong: %v", gotAuth)
	}
	foundPageToken := false
	for _, p := range gotPaths {
		if strings.Contains(p, "pageSize=200") && strings.Contains(p, "pageToken=page+2") {
			foundPageToken = true
		}
	}
	if !foundPageToken {
		t.Fatalf("pagination pageToken query missing: %v", gotPaths)
	}

	// Error cases: bad day, bad limit, upstream failures.
	rec, body = doReqRaw(h, http.MethodGet, "/api/memos?day=2024-02-30", "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(body["error"].(string), "2024-02-30") || body["hint"] != catEN["err.hint.day"] {
		t.Fatalf("bad day error mismatch: code=%d body=%v", rec.Code, body)
	}
	for _, q := range []string{"limit=0", "limit=501", "limit=abc", "limit="} {
		rec, _ = doReqRaw(h, http.MethodGet, "/api/memos?"+q, "")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s expected 422, got %d", q, rec.Code)
		}
	}

	// Bad date (valid format, valid day) after configured but before fetch.
	beforeCalls := len(gotPaths)
	rec, body = doReqRaw(h, http.MethodGet, "/api/memos?day=not-a-day", "")
	if rec.Code != http.StatusBadRequest || body["error"] != "Unsupported date argument: not-a-day" {
		t.Fatalf("bad day text mismatch: %v", body)
	}
	if len(gotPaths) != beforeCalls {
		t.Fatal("invalid day must not hit upstream")
	}

	// Upstream HTTP >= 400 error format.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "bad token")
	}))
	defer errSrv.Close()
	writeTestEnv(t, dir, errSrv.URL, "bad")
	rec, body = doReqRaw(h, http.MethodGet, "/api/memos", "")
	if rec.Code != http.StatusBadRequest || body["error"] != "Failed to list memos. Status: 401\nbad token" || body["hint"] != catEN["err.hint.check_instance"] {
		t.Fatalf("upstream 401 error mismatch: %v", body)
	}

	// Invalid JSON error format.
	jsonErrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "<html>not json</html>")
	}))
	defer jsonErrSrv.Close()
	writeTestEnv(t, dir, jsonErrSrv.URL, "tok")
	rec, body = doReqRaw(h, http.MethodGet, "/api/memos", "")
	if rec.Code != http.StatusBadRequest || body["error"] != "Failed to parse memos API response as JSON." {
		t.Fatalf("invalid json error mismatch: %v", body)
	}

	// Legacy array response support.
	arrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": "a1", "createTime": now.Format(time.RFC3339), "content": "array memo"}})
	}))
	defer arrSrv.Close()
	writeTestEnv(t, dir, arrSrv.URL, "tok")
	rec, body = doReqRaw(h, http.MethodGet, "/api/memos?day=all", "")
	if rec.Code != http.StatusOK || body["total_fetched"].(float64) != 1 {
		t.Fatalf("array response failed: %v", body)
	}
}

func TestCreateMemoWithMockBackend(t *testing.T) {
	dir := setupTempConfig(t)

	var capturedAuth string
	var capturedBody map[string]any
	statusToReturn := http.StatusOK
	respBody := `{"name":"memos/new-123","createTime":"2025-03-04T05:06:07Z"}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/memos" {
			t.Errorf("unexpected upstream request %s %s", r.Method, r.URL.Path)
		}
		capturedAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&capturedBody)
		w.WriteHeader(statusToReturn)
		_, _ = io.WriteString(w, respBody)
	}))
	defer srv.Close()
	writeTestEnv(t, dir, srv.URL, "create-token")

	h := newMux()
	rec, body := doReqRaw(h, http.MethodPost, "/api/memos", `{"content":"  记得喝水 <b> & <i>  "}`)
	if rec.Code != http.StatusOK || body["ok"] != true {
		t.Fatalf("create failed: %d %v", rec.Code, body)
	}
	memo := body["memo"].(map[string]any)
	if memo["id"] != "memos/new-123" || memo["content"] != "记得喝水 <b> & <i>" || memo["time"] != "2025-03-04T05:06:07Z" {
		t.Fatalf("memo result wrong: %v", memo)
	}
	if capturedAuth != "Bearer create-token" {
		t.Fatalf("upstream auth header=%q", capturedAuth)
	}
	if capturedBody["visibility"] != "PRIVATE" || capturedBody["content"] != "记得喝水 <b> & <i>" || len(capturedBody) != 2 {
		t.Fatalf("upstream payload wrong: %v", capturedBody)
	}

	// Fallback id from data.id and non-JSON response.
	respBody = "not json"
	rec, body = doReqRaw(h, http.MethodPost, "/api/memos", `{"content":"ok"}`)
	if rec.Code != http.StatusOK || body["memo"].(map[string]any)["id"] != "" || body["memo"].(map[string]any)["time"] != "" {
		t.Fatalf("non-json create response mismatch: %v", body)
	}

	// Upstream failure with body -> hint is body text (max 200 runes).
	statusToReturn = http.StatusForbidden
	respBody = strings.Repeat("错", 250)
	rec, body = doReqRaw(h, http.MethodPost, "/api/memos", `{"content":"hi"}`)
	if rec.Code != http.StatusBadRequest || body["error"] != "Creating the memo failed (HTTP 403)" || len([]rune(body["hint"].(string))) != 200 {
		t.Fatalf("403 error mismatch: code=%d hintLen=%d body=%v", rec.Code, len([]rune(body["hint"].(string))), body)
	}

	// Upstream failure with empty body -> localized hint.
	respBody = ""
	rec, body = doReqRaw(h, http.MethodPost, "/api/memos", `{"content":"hi"}`)
	if body["hint"] != catEN["err.hint.network_or_token"] {
		t.Fatalf("empty-body hint mismatch: %v", body)
	}

	// Network error (closed server).
	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()
	writeTestEnv(t, dir, closedURL, "tok")
	rec, body = doReq(h, http.MethodPost, "/api/memos", `{"content":"hi"}`, map[string]string{"X-IHub-Locale": "zh-CN"})
	if rec.Code != http.StatusBadRequest || !strings.HasPrefix(body["error"].(string), "请求 memos 失败: ") {
		t.Fatalf("network failure localized error mismatch: %v", body)
	}
}

func TestEnvSettingsFilePrecedenceAndParsing(t *testing.T) {
	base := t.TempDir()
	settingsDir := filepath.Join(base, "custom-settings")
	if err := os.MkdirAll(settingsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IHUB_SETTINGS_FILE", filepath.Join(settingsDir, "ihub.yaml"))
	t.Setenv("IHUB_CONFIG_DIR", filepath.Join(base, "should-be-ignored"))

	envPath := filepath.Join(settingsDir, ".env")
	rawEnv := "A = \"quoted\"\n# comment\nnoequals\nB='single'\nC= plain \n"
	if err := os.WriteFile(envPath, []byte(rawEnv), 0o644); err != nil {
		t.Fatal(err)
	}
	if envFilePath() != envPath {
		t.Fatalf("envFilePath=%s want %s", envFilePath(), envPath)
	}
	m, order := readEnvFile(envPath)
	if m["A"] != "quoted" || m["B"] != "single" || m["C"] != "plain" || len(order) != 3 {
		t.Fatalf("env parse mismatch: m=%v order=%v", m, order)
	}
}

func TestAssetsEndpoint(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "panel"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "panel", "app.js"), []byte("console.log(1);"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "panel", "style.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IHUB_PLUGIN_DIR", dir)

	h := newMux()
	req := httptest.NewRequest(http.MethodGet, "/api/memos/assets/app.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") || rec.Body.String() != "console.log(1);" {
		t.Fatalf("js asset wrong: code=%d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/memos/assets/style.css", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("css asset wrong: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}

	for _, bad := range []string{"missing.js", "..\\main.go", "a..b.js"} {
		req = httptest.NewRequest(http.MethodGet, "/api/memos/assets/"+bad, nil)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 for %q, got %d", bad, rec.Code)
		}
	}

	// Default IHUB_PLUGIN_DIR="." resolves panel/index.html from package working dir.
	t.Setenv("IHUB_PLUGIN_DIR", "")
	req = httptest.NewRequest(http.MethodGet, "/api/memos/assets/index.html", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("default plugin dir index.html failed: code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
