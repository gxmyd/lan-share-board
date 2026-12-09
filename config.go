package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Config 是运行配置，对应磁盘上的 config.json。
// 加载策略：先填入默认值，再用 JSON 覆盖已有字段，因此旧版配置文件缺字段也能兼容。
type Config struct {
	Host        string `json:"host"`         // 监听地址，默认 0.0.0.0（局域网可访问）
	Port        int    `json:"port"`         // 监听端口，默认 8080
	DataDir     string `json:"data_dir"`     // 数据目录，相对路径基于配置文件所在目录
	MaxTextMB   int    `json:"max_text_mb"`  // 单次文字上限（MB）
	MaxFileMB   int    `json:"max_file_mb"`  // 单个文件上限（MB）
	PollMS      int    `json:"poll_ms"`      // 前端自动刷新间隔（毫秒）
	OpenBrowser bool   `json:"open_browser"` // Windows 启动后自动打开浏览器
	LogRequests bool   `json:"log_requests"` // 是否打印访问日志

	path string // 配置文件实际路径，不参与 JSON
}

func defaultConfig() Config {
	return Config{
		Host:        "0.0.0.0",
		Port:        8080,
		DataDir:     "share_data",
		MaxTextMB:   200,
		MaxFileMB:   2048,
		PollMS:      2000,
		OpenBrowser: true,
		LogRequests: false,
	}
}

// resolveConfigPath 决定使用哪个配置文件：
// 1) -config 显式指定；2) 可执行文件同目录的 config.json；3) 当前工作目录的 config.json；
// 都不存在时，优先在可执行文件同目录创建（部署场景），否则在当前目录创建。
func resolveConfigPath(explicit string) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		return abs, nil
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "config.json"))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "config.json"))
	}
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	if len(candidates) > 0 {
		return candidates[0], nil
	}
	return "", errors.New("无法确定配置文件位置")
}

// loadConfig 读取配置；文件不存在时写入一份默认配置，方便用户直接改端口。
func loadConfig(explicit string) (Config, error) {
	cfg := defaultConfig()
	path, err := resolveConfigPath(explicit)
	if err != nil {
		return cfg, err
	}
	cfg.path = path

	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return cfg, fmt.Errorf("读取配置文件失败: %w", err)
		}
		if err := writeDefaultConfig(path, cfg); err != nil {
			return cfg, fmt.Errorf("配置文件不存在且创建失败: %w", err)
		}
		fmt.Printf("未找到配置文件，已生成默认配置：%s\n", path)
		return cfg, cfg.validate()
	}

	// 允许 UTF-8 BOM，避免记事本另存后解析失败
	data = []byte(strings.TrimPrefix(string(data), "\ufeff"))
	// 允许 // 与 /* */ 注释、行尾多余逗号，方便直接在配置里写说明
	clean := cleanJSON(data)
	if err := json.Unmarshal(clean, &cfg); err != nil {
		return cfg, fmt.Errorf("配置文件格式错误（%s）: %w", path, err)
	}
	if msgs := unknownKeyHints(clean); len(msgs) > 0 {
		// 字段名写错时 JSON 不会报错，只会被忽略；这里主动提示，避免「改了却不生效」
		for _, m := range msgs {
			fmt.Printf("配置提示：%s（文件 %s）\n", m, path)
		}
	}
	if err := cfg.validate(); err != nil {
		return cfg, fmt.Errorf("配置不合法（%s）: %w", path, err)
	}
	return cfg, nil
}

func writeDefaultConfig(path string, cfg Config) error {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, defaultConfigTemplate(cfg), 0o644); err != nil {
		return err
	}
	return nil
}

// defaultConfigTemplate 生成带中文说明的默认配置。
// 这是「带注释的 JSON」，标准 JSON 解析器不认，但本程序会先去掉注释再解析。
func defaultConfigTemplate(cfg Config) []byte {
	return []byte(fmt.Sprintf(`// 共享剪贴板配置文件
// 改完保存，重启服务生效。支持 // 注释，也允许每行末尾多一个逗号。
// 某一项不确定就保持原样；删掉某项则自动使用默认值。

{
  // 监听端口。局域网访问地址就是 http://本机IP:端口/
  // 例如改成 9000，则访问 http://192.168.1.10:9000/
  "port": %d,

  // 监听地址。0.0.0.0 = 允许局域网其他设备访问；只想本机使用改成 127.0.0.1
  "host": %q,

  // 数据存储目录（文字和上传的文件都放这里）。
  // 默认值 share_data 表示：和本配置文件同一个文件夹下的 share_data 文件夹；
  // 从哪个目录启动都不影响（双击、cmd、计划任务结果一样）。
  // 也可以写绝对路径，例如 "D:/share_data" 或 "D:\\share_data"。
  "data_dir": %q,

  // 单次上传文字的大小上限，单位 MB
  "max_text_mb": %d,

  // 单个文件的大小上限，单位 MB（默认 2048 即 2GB）
  "max_file_mb": %d,

  // 网页自动刷新间隔，单位毫秒，最小 500（即 0.5 秒）
  "poll_ms": %d,

  // Windows 下启动后是否自动打开浏览器：true 打开，false 不打开
  "open_browser": %t,

  // 是否在窗口打印每次访问日志：排障时改成 true，平时 false 更清爽
  "log_requests": %t
}
`, cfg.Port, cfg.Host, cfg.DataDir, cfg.MaxTextMB, cfg.MaxFileMB, cfg.PollMS, cfg.OpenBrowser, cfg.LogRequests))
}

// cleanJSON 去掉 JSON 里的注释与多余逗号。
// 字符串内的 //（如 "http://..."）会被正确保留。
func cleanJSON(src []byte) []byte {
	return dropTrailingCommas(stripJSONComments(src))
}

func stripJSONComments(src []byte) []byte {
	out := make([]byte, 0, len(src))
	inString, escaped := false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			out = append(out, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++ // 跳过结尾的 '/'
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return out
}

// dropTrailingCommas 去掉 } 或 ] 前多余的逗号，容忍「最后一项后面还带逗号」的写法。
func dropTrailingCommas(src []byte) []byte {
	out := make([]byte, 0, len(src))
	inString, escaped := false, false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			out = append(out, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			out = append(out, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\r' || src[j] == '\n') {
				j++
			}
			if j < len(src) && (src[j] == '}' || src[j] == ']') {
				continue // 丢弃这个逗号
			}
		}
		out = append(out, c)
	}
	return out
}

func (c *Config) validate() error {
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port 必须在 1-65535 之间，当前为 %d", c.Port)
	}
	if strings.TrimSpace(c.Host) == "" {
		return errors.New("host 不能为空，局域网共享请填 0.0.0.0")
	}
	if strings.TrimSpace(c.DataDir) == "" {
		return errors.New("data_dir 不能为空")
	}
	if c.MaxTextMB < 1 {
		return errors.New("max_text_mb 必须大于 0")
	}
	if c.MaxFileMB < 1 {
		return errors.New("max_file_mb 必须大于 0")
	}
	if c.PollMS < 500 {
		return errors.New("poll_ms 不能小于 500")
	}
	return nil
}

// configDir 返回配置文件所在目录，数据目录的相对路径以它为基准。
func (c *Config) configDir() string {
	return filepath.Dir(c.path)
}

func (c *Config) dataPath() string {
	if filepath.IsAbs(c.DataDir) {
		return c.DataDir
	}
	return filepath.Join(c.configDir(), c.DataDir)
}

func (c *Config) addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

func (c *Config) maxTextBytes() int64 {
	return int64(c.MaxTextMB) * 1024 * 1024
}

func (c *Config) maxFileBytes() int64 {
	return int64(c.MaxFileMB) * 1024 * 1024
}

// 已知配置项，用于发现写错的字段名。
var knownConfigKeys = map[string]bool{
	"host":         true,
	"port":         true,
	"data_dir":     true,
	"max_text_mb":  true,
	"max_file_mb":  true,
	"poll_ms":      true,
	"open_browser": true,
	"log_requests": true,
}

// unknownKeyHints 找出配置里不认识的项，并尽量猜出用户想写哪一项。
func unknownKeyHints(data []byte) []string {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		if !knownConfigKeys[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if guess := closestKnownKey(k); guess != "" {
			out = append(out, fmt.Sprintf("未知配置项 %q 已忽略，是不是想写 %q？", k, guess))
		} else {
			out = append(out, fmt.Sprintf("未知配置项 %q 已忽略", k))
		}
	}
	return out
}

// closestKnownKey 返回与 key 最接近且差异不超过 2 个字符的已知项，找不到返回空串。
func closestKnownKey(key string) string {
	lower := strings.ToLower(key)
	best, bestDist := "", 3
	for k := range knownConfigKeys {
		d := editDistance(lower, k)
		if d < bestDist || (d == bestDist && k < best) {
			best, bestDist = k, d
		}
	}
	return best
}

// editDistance 计算两个短字符串的编辑距离（插入/删除/替换各算 1）。
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := 0; j <= len(rb); j++ {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = minInt(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func minInt(vals ...int) int {
	m := vals[0]
	for _, v := range vals[1:] {
		if v < m {
			m = v
		}
	}
	return m
}
