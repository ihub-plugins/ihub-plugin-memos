package main

import (
	"strings"
	"testing"
)

func TestMemosCLITextReadable(t *testing.T) {
	emptyZh := memosListCLIText(nil, "today", 0, 0, "zh-CN")
	if emptyZh != "今天还没有记录。" {
		t.Fatalf("unexpected empty zh: %q", emptyZh)
	}
	emptyEn := memosListCLIText(nil, "yesterday", 0, 10, "en")
	if !strings.Contains(emptyEn, "Yesterday") {
		t.Fatalf("unexpected empty en: %q", emptyEn)
	}
	items := []map[string]any{
		{"time": "2026-12-31 09:05:12", "preview": "第一条笔记内容", "tags": []any{"work"}},
	}
	s := memosListCLIText(items, "today", 1, 20, "zh-CN")
	if !strings.Contains(s, "今天 · 共 1 条") || !strings.Contains(s, "12-31 09:05") || !strings.Contains(s, "#work") {
		t.Fatalf("unexpected list text: %s", s)
	}
	created := memoCreatedCLIText("  多行\n笔记   测试  ", "zh-CN")
	if !strings.Contains(created, "多行 笔记 测试") {
		t.Fatalf("unexpected created text: %s", created)
	}
}
