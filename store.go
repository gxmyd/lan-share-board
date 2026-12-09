package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FileMeta 与前端 /state 返回结构保持一致，字段名沿用原版 Python 实现。
type FileMeta struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Time int64  `json:"time"` // Unix 秒
}

type State struct {
	Text  string     `json:"text"`
	Files []FileMeta `json:"files"`
}

var errNotFound = errors.New("文件不存在")

// Store 负责 manifest 与文件本体的读写，所有公开方法内部持锁。
type Store struct {
	mu       sync.Mutex
	dir      string // share_data
	fileDir  string // share_data/files
	manifest string // share_data/manifest.json
}

func NewStore(dir string) (*Store, error) {
	s := &Store{
		dir:      dir,
		fileDir:  filepath.Join(dir, "files"),
		manifest: filepath.Join(dir, "manifest.json"),
	}
	if err := os.MkdirAll(s.fileDir, 0o755); err != nil {
		return nil, err
	}
	return s, nil
}

// loadLocked 读取 manifest；文件缺失或损坏时返回空状态（与原版容错行为一致）。
func (s *Store) loadLocked() State {
	st := State{Files: []FileMeta{}}
	data, err := os.ReadFile(s.manifest)
	if err != nil {
		return st
	}
	var raw struct {
		Text  string      `json:"text"`
		Files []*FileMeta `json:"files"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return st
	}
	st.Text = raw.Text
	for _, f := range raw.Files {
		if f == nil || f.ID == "" {
			continue
		}
		if f.Name == "" {
			f.Name = f.ID
		}
		if f.Time == 0 {
			f.Time = time.Now().Unix()
		}
		st.Files = append(st.Files, *f)
	}
	return st
}

// saveLocked 用「临时文件 + 原子替换」写 manifest，避免进程中断留下半截 JSON。
// Windows 上改名偶发被占用，做少量重试。
func (s *Store) saveLocked(st State) error {
	if st.Files == nil {
		st.Files = []FileMeta{}
	}
	data, err := marshalJSON(st)
	if err != nil {
		return err
	}
	tmp := s.manifest + ".tmp"
	fh, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := fh.Write(data); err != nil {
		fh.Close()
		os.Remove(tmp)
		return err
	}
	if err := fh.Sync(); err != nil {
		fh.Close()
		os.Remove(tmp)
		return err
	}
	if err := fh.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	var renameErr error
	for attempt := 0; attempt < 5; attempt++ {
		if renameErr = os.Rename(tmp, s.manifest); renameErr == nil {
			return nil
		}
		time.Sleep(time.Duration(20*(attempt+1)) * time.Millisecond)
	}
	os.Remove(tmp)
	return renameErr
}

func (s *Store) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.Files = append([]FileMeta{}, st.Files...)
	return st
}

func (s *Store) SetText(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.Text = text
	return s.saveLocked(st)
}

func (s *Store) ClearText() error {
	return s.SetText("")
}

// AddFile 登记已落盘的文件。
func (s *Store) AddFile(meta FileMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.Files = append(st.Files, meta)
	return s.saveLocked(st)
}

// DeleteFile 先更新索引，再物理删除磁盘文件。
func (s *Store) DeleteFile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	kept := make([]FileMeta, 0, len(st.Files))
	found := false
	for _, f := range st.Files {
		if f.ID == id {
			found = true
			continue
		}
		kept = append(kept, f)
	}
	if !found {
		return errNotFound
	}
	st.Files = kept
	if err := s.saveLocked(st); err != nil {
		return err
	}
	s.removeFileLocked(id)
	return nil
}

func (s *Store) ClearFiles() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	for _, f := range st.Files {
		s.removeFileLocked(f.ID)
	}
	st.Files = []FileMeta{}
	return s.saveLocked(st)
}

// FileName 返回文件展示名，用于下载时的 Content-Disposition。
func (s *Store) FileName(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	for _, f := range st.Files {
		if f.ID == id {
			return f.Name, true
		}
	}
	return "", false
}

func (s *Store) removeFileLocked(id string) {
	if id == "" || !isSafeID(id) {
		return
	}
	if err := os.Remove(filepath.Join(s.fileDir, id)); err != nil && !os.IsNotExist(err) {
		// 删除失败不阻塞索引更新，下次启动的孤儿清理会再试一次
	}
}

// CleanupOrphans 启动时删除不在索引里的残留文件（如上传中断产生的半截文件）。
func (s *Store) CleanupOrphans() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	known := make(map[string]struct{}, len(st.Files))
	for _, f := range st.Files {
		known[f.ID] = struct{}{}
	}
	entries, err := os.ReadDir(s.fileDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if _, ok := known[name]; ok {
			continue
		}
		if err := os.Remove(filepath.Join(s.fileDir, name)); err == nil {
			removed++
		}
	}
	return removed
}

// isSafeID 限制文件 ID 字符集，杜绝 ../ 之类的路径穿越。
func isSafeID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// newFileID 生成 16 位 URL 安全随机 ID（与原版 token_urlsafe 用途一致）。
func newFileID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
