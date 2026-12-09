package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func TestCleanJSONKeepsURLsAndDropsComments(t *testing.T) {
	src := `{
  // 行注释
  "port": 8080,
  "url": "http://example.com/a//b", // 行尾注释
  /* 块注释 */
  "path": "D:\\share\\data",
}`
	var v struct {
		Port int    `json:"port"`
		URL  string `json:"url"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(cleanJSON([]byte(src)), &v); err != nil {
		t.Fatalf("清理注释后仍无法解析: %v", err)
	}
	if v.Port != 8080 || v.URL != "http://example.com/a//b" || v.Path != `D:\share\data` {
		t.Fatalf("解析结果不对: %+v", v)
	}
}

func TestLoadConfigWithComments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	content := `{
  "port": 9123,            // 端口
  "data_dir": "data//共享", // 相对路径，故意带双斜杠
}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatalf("带注释的配置应当能读取: %v", err)
	}
	if cfg.Port != 9123 || cfg.DataDir != "data//共享" {
		t.Fatalf("配置值不对: %+v", cfg)
	}
	if cfg.Host != "0.0.0.0" || cfg.MaxFileMB != 2048 || !cfg.OpenBrowser {
		t.Fatalf("缺失字段未补默认值: %+v", cfg)
	}
	want := filepath.Join(dir, "data", "共享")
	if cfg.dataPath() != want {
		t.Fatalf("dataPath = %q, 期望 %q", cfg.dataPath(), want)
	}
}

func TestGeneratedConfigIsReadableAndLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := defaultConfig()
	cfg.path = path
	if err := writeDefaultConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "监听端口") {
		t.Fatal("生成的默认配置缺少中文说明")
	}
	got, err := loadConfig(path)
	if err != nil {
		t.Fatalf("生成的默认配置应可直接读取: %v", err)
	}
	if got.Port != 8080 || got.DataDir != "share_data" {
		t.Fatalf("默认配置值不对: %+v", got)
	}
}

func TestUnknownKeyHints(t *testing.T) {
	hints := unknownKeyHints(cleanJSON([]byte(`{
	  "dat_dir": "x",     // 少写了一个 a
	  "port": 8080,
	  "note": "随便加的一项"
	}`)))
	if len(hints) != 2 {
		t.Fatalf("应提示 2 个未知项，实际 %d: %v", len(hints), hints)
	}
	if !strings.Contains(hints[0], "data_dir") {
		t.Fatalf("dat_dir 应被猜测为 data_dir，实际提示: %s", hints[0])
	}
	if strings.Contains(hints[1], "是不是想写") {
		t.Fatalf("完全无关的键不该乱猜: %s", hints[1])
	}
}
