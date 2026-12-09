package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const version = "3.0"

// WebServer 承载全部 HTTP 路由，行为与原版 Python 实现一一对应。
type WebServer struct {
	cfg   Config
	store *Store
	index []byte
}

func (s *WebServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	defer func() {
		if s.cfg.LogRequests {
			log.Printf("%s %s %s %d %s", r.RemoteAddr, r.Method, r.URL.RequestURI(),
				rec.status, time.Since(started).Round(time.Millisecond))
		}
	}()

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleGet(rec, r)
	case http.MethodPost:
		s.handlePost(rec, r)
	default:
		rec.Header().Set("Allow", "GET, HEAD, POST")
		s.writeError(rec, http.StatusMethodNotAllowed, "方法不支持")
	}
}

func (s *WebServer) handleGet(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/" || path == "/index.html":
		s.writeBody(w, http.StatusOK, "text/html; charset=utf-8", s.index)
	case path == "/favicon.ico":
		w.WriteHeader(http.StatusNoContent)
	case path == "/state":
		s.writeJSON(w, s.store.Snapshot())
	case strings.HasPrefix(path, "/file/"):
		s.download(w, r, strings.TrimPrefix(path, "/file/"))
	default:
		s.writeNotFound(w, "页面不存在")
	}
}

func (s *WebServer) handlePost(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	switch {
	case path == "/text":
		s.setText(w, r)
	case path == "/clear_text":
		s.okOrError(w, s.store.ClearText())
	case path == "/clear_files":
		s.okOrError(w, s.store.ClearFiles())
	case path == "/upload":
		s.upload(w, r)
	case strings.HasPrefix(path, "/delete/"):
		s.deleteFile(w, strings.TrimPrefix(path, "/delete/"))
	default:
		s.writeNotFound(w, "页面不存在")
	}
}

func (s *WebServer) setText(w http.ResponseWriter, r *http.Request) {
	limit := s.cfg.maxTextBytes()
	if r.ContentLength > limit {
		s.writeJSON(w, map[string]any{"ok": false, "error": "内容过大"})
		return
	}
	// 用 LimitReader 兜底，兼顾 chunked 提交（无 Content-Length）
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		s.writeJSON(w, map[string]any{"ok": false, "error": "读取内容失败"})
		return
	}
	if int64(len(body)) > limit {
		s.writeJSON(w, map[string]any{"ok": false, "error": "内容过大"})
		return
	}
	if err := s.store.SetText(string(body)); err != nil {
		s.writeJSON(w, map[string]any{"ok": false, "error": "保存失败"})
		return
	}
	s.writeJSON(w, map[string]any{"ok": true})
}

func (s *WebServer) upload(w http.ResponseWriter, r *http.Request) {
	name := sanitizeName(r.URL.Query().Get("name"))
	if name == "" {
		name = "file"
	}
	maxBytes := s.cfg.maxFileBytes()
	tooBig := fmt.Sprintf("文件超过 %dMB 限制", s.cfg.MaxFileMB)

	length := r.ContentLength
	if length > maxBytes {
		s.writeJSON(w, map[string]any{"ok": false, "error": tooBig})
		return
	}
	if length == 0 {
		s.writeJSON(w, map[string]any{"ok": false, "error": "空文件"})
		return
	}

	fid, err := newFileID()
	if err != nil {
		s.writeJSON(w, map[string]any{"ok": false, "error": "生成文件标识失败"})
		return
	}
	fp := filepath.Join(s.store.fileDir, fid)
	fh, err := os.OpenFile(fp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		s.writeJSON(w, map[string]any{"ok": false, "error": "无法创建文件"})
		return
	}

	// 分块流式落盘，不把大文件整体读进内存
	var written int64
	var copyErr error
	if length >= 0 {
		written, copyErr = io.CopyN(fh, r.Body, length)
	} else {
		written, copyErr = io.Copy(fh, io.LimitReader(r.Body, maxBytes+1))
	}
	if copyErr == nil && length < 0 && written > maxBytes {
		copyErr = fmt.Errorf("超过大小限制")
	}
	if copyErr == nil {
		copyErr = fh.Sync()
	}
	if closeErr := fh.Close(); copyErr == nil {
		copyErr = closeErr
	}

	if copyErr != nil || (length >= 0 && written != length) {
		os.Remove(fp)
		if copyErr != nil && copyErr.Error() == "超过大小限制" {
			s.writeJSON(w, map[string]any{"ok": false, "error": tooBig})
		} else {
			s.writeJSON(w, map[string]any{"ok": false, "error": "写入失败"})
		}
		return
	}

	meta := FileMeta{ID: fid, Name: name, Size: written, Time: time.Now().Unix()}
	if err := s.store.AddFile(meta); err != nil {
		os.Remove(fp)
		s.writeJSON(w, map[string]any{"ok": false, "error": "保存索引失败"})
		return
	}
	s.writeJSON(w, map[string]any{"ok": true, "id": fid, "name": name, "size": written})
}

func (s *WebServer) download(w http.ResponseWriter, r *http.Request, fid string) {
	if !isSafeID(fid) {
		s.writeNotFound(w, "文件不存在或已删除")
		return
	}
	fp := filepath.Join(s.store.fileDir, fid)
	st, err := os.Stat(fp)
	if err != nil || st.IsDir() {
		s.writeNotFound(w, "文件不存在或已删除")
		return
	}
	fh, err := os.Open(fp)
	if err != nil {
		s.writeNotFound(w, "文件不存在或已删除")
		return
	}
	defer fh.Close()

	name, ok := s.store.FileName(fid)
	if !ok || name == "" {
		name = fid
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	h.Set("Content-Disposition", contentDisposition(name))
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	// 1MB 分块拷贝，避免大文件占用内存
	buf := make([]byte, 1024*1024)
	for {
		n, rerr := fh.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return // 客户端中断下载属正常现象
			}
		}
		if rerr != nil {
			return
		}
	}
}

func (s *WebServer) deleteFile(w http.ResponseWriter, fid string) {
	if !isSafeID(fid) {
		s.writeJSON(w, map[string]any{"ok": false, "error": "非法文件"})
		return
	}
	if err := s.store.DeleteFile(fid); err != nil {
		s.writeJSON(w, map[string]any{"ok": false, "error": "文件不存在"})
		return
	}
	s.writeJSON(w, map[string]any{"ok": true})
}

func (s *WebServer) okOrError(w http.ResponseWriter, err error) {
	if err != nil {
		s.writeJSON(w, map[string]any{"ok": false, "error": "操作失败"})
		return
	}
	s.writeJSON(w, map[string]any{"ok": true})
}

func (s *WebServer) writeBody(w http.ResponseWriter, code int, ctype string, body []byte) {
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if len(body) > 0 {
		_, _ = w.Write(body)
	}
}

func (s *WebServer) writeJSON(w http.ResponseWriter, obj any) {
	data, err := marshalJSON(obj)
	if err != nil {
		data = []byte(`{"ok":false,"error":"序列化失败"}`)
	}
	s.writeBody(w, http.StatusOK, "application/json; charset=utf-8", data)
}

func (s *WebServer) writeNotFound(w http.ResponseWriter, msg string) {
	s.writeBody(w, http.StatusNotFound, "text/html; charset=utf-8",
		[]byte("<h1>404</h1><p>"+msg+"</p>"))
}

func (s *WebServer) writeError(w http.ResponseWriter, code int, msg string) {
	s.writeBody(w, code, "text/html; charset=utf-8", []byte("<h1>"+strconv.Itoa(code)+"</h1><p>"+msg+"</p>"))
}

// marshalJSON 关闭 HTML 转义，让 <、>、& 原样输出（与原版 Python 的 json.dumps 一致）。
func marshalJSON(obj any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// sanitizeName 清理上传文件名：去掉路径分隔符与控制字符，保留中文等原始字符。
func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = strings.ReplaceAll(name, "\\", "_")
	name = strings.ReplaceAll(name, "/", "_")
	var b strings.Builder
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	// 超长文件名（>200 字符）截断，避免响应头过长
	if runes := []rune(out); len(runes) > 200 {
		out = string(runes[:200])
	}
	return out
}

// contentDisposition 生成兼容各家浏览器的下载头：ASCII 回退名 + RFC 5987 UTF-8 名。
func contentDisposition(name string) string {
	var ascii strings.Builder
	for _, r := range name {
		if r >= 0x20 && r < 0x7f && r != '"' && r != '\\' {
			ascii.WriteRune(r)
		}
	}
	fallback := ascii.String()
	// 纯中文文件名会退化成「 .txt」这种形式，给个可读的默认名
	if !hasASCIIAlnum(strings.TrimSuffix(fallback, asciiExt(name))) {
		fallback = "download" + asciiExt(name)
	}
	encoded := strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	return `attachment; filename="` + fallback + `"; filename*=UTF-8''` + encoded
}

func hasASCIIAlnum(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return true
		}
	}
	return false
}

// asciiExt 返回纯 ASCII 的扩展名（含点），无法确定时返回空字符串。
func asciiExt(name string) string {
	ext := filepath.Ext(name)
	if len(ext) < 2 || len(ext) > 10 {
		return ""
	}
	for _, r := range ext[1:] {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return ""
		}
	}
	return ext
}
