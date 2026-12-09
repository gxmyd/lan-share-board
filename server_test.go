package main

import (
	"strings"
	"testing"
)

func TestContentDisposition(t *testing.T) {
	cases := []struct {
		name     string
		contains []string
	}{
		{"报告.pdf", []string{`filename="download.pdf"`, "filename*=UTF-8''%E6%8A%A5%E5%91%8A.pdf"}},
		{"report.pdf", []string{`filename="report.pdf"`}},
		{"测试 文件.txt", []string{"filename*=UTF-8''%E6%B5%8B%E8%AF%95%20%E6%96%87%E4%BB%B6.txt"}},
		{`a"b\c.txt`, []string{`filename="abc.txt"`}},
	}
	for _, c := range cases {
		got := contentDisposition(c.name)
		for _, want := range c.contains {
			if !strings.Contains(got, want) {
				t.Errorf("contentDisposition(%q) = %q, 缺少 %q", c.name, got, want)
			}
		}
	}
}

func TestIsSafeID(t *testing.T) {
	ok := []string{"abcDEF123_-x", "nq9IC4rd9fMW2tZu"}
	bad := []string{"", "../config.json", "a/b", "a\\b", "..", "id with space", strings.Repeat("a", 65)}
	for _, id := range ok {
		if !isSafeID(id) {
			t.Errorf("isSafeID(%q) 应为 true", id)
		}
	}
	for _, id := range bad {
		if isSafeID(id) {
			t.Errorf("isSafeID(%q) 应为 false", id)
		}
	}
}

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"  report.pdf  ": "report.pdf",
		"../etc/passwd":  ".._etc_passwd",
		"a\x00b\nc.txt":  "abc.txt",
		"中文 文件.txt":      "中文 文件.txt",
	}
	for in, want := range cases {
		if got := sanitizeName(in); got != want {
			t.Errorf("sanitizeName(%q) = %q, 期望 %q", in, got, want)
		}
	}
}

func TestConfigDefaultsFillMissingFields(t *testing.T) {
	cfg := defaultConfig()
	if cfg.Port != 8080 || cfg.Host != "0.0.0.0" || cfg.MaxFileMB != 2048 || !cfg.OpenBrowser {
		t.Fatalf("默认配置不符合预期: %+v", cfg)
	}
	if err := cfg.validate(); err != nil {
		t.Fatalf("默认配置应当合法: %v", err)
	}
	bad := defaultConfig()
	bad.Port = 70000
	if err := bad.validate(); err == nil {
		t.Fatal("端口越界应当校验失败")
	}
}
