// Package web은 빌드된 React 화면(frontend/dist)을 내보낸다.
// 파일이 없는 주소(/judge 등)는 index.html을 보내 화면 쪽 라우터가 처리하게 한다.
package web

import (
	"bytes"
	"compress/gzip"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

func Handler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	index := filepath.Join(dir, "index.html")
	gz := &gzipCache{files: map[string][]byte{}}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// path.Clean으로 ".."을 없애 dir 밖의 파일은 열 수 없게 한다.
		clean := path.Clean("/" + r.URL.Path)
		file := filepath.Join(dir, filepath.FromSlash(clean))
		if strings.HasPrefix(clean, "/assets/") {
			// 빌드 파일 이름에 내용 해시가 들어 있어 오래 캐시해도 안전하다.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			if gz.serve(w, r, file) {
				return
			}
			files.ServeHTTP(w, r)
			return
		}
		if info, err := os.Stat(file); err == nil && !info.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, index)
	})
}

// gzipCache는 JS·CSS를 한 번만 압축해 메모리에 두고 재사용한다 (빌드 파일은 바뀌지 않으므로).
// 느린 회선에서 화면 파일 전송량을 약 3분의 1로 줄인다.
type gzipCache struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (c *gzipCache) serve(w http.ResponseWriter, r *http.Request, file string) bool {
	ext := filepath.Ext(file)
	if (ext != ".js" && ext != ".css") || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		return false
	}
	data, ok := c.get(file)
	if !ok {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", mime.TypeByExtension(ext))
	h.Set("Content-Encoding", "gzip")
	h.Set("Vary", "Accept-Encoding")
	_, _ = w.Write(data)
	return true
}

func (c *gzipCache) get(file string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if data, ok := c.files[file]; ok {
		return data, true
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(raw)
	if zw.Close() != nil {
		return nil, false
	}
	c.files[file] = buf.Bytes()
	return c.files[file], true
}

// Available은 빌드된 화면이 있는지 확인한다 (개발 중에는 Vite가 화면을 내보내므로 없을 수 있다).
func Available(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "index.html"))
	return err == nil
}
