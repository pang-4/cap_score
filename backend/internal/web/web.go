// Package web은 빌드된 React 화면(frontend/dist)을 내보낸다.
// 파일이 없는 주소(/judge 등)는 index.html을 보내 화면 쪽 라우터가 처리하게 한다.
package web

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func Handler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	index := filepath.Join(dir, "index.html")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// path.Clean으로 ".."을 없애 dir 밖의 파일은 열 수 없게 한다.
		clean := path.Clean("/" + r.URL.Path)
		if strings.HasPrefix(clean, "/assets/") {
			// 빌드 파일 이름에 내용 해시가 들어 있어 오래 캐시해도 안전하다.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			files.ServeHTTP(w, r)
			return
		}
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(clean))); err == nil && !info.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, index)
	})
}

// Available은 빌드된 화면이 있는지 확인한다 (개발 중에는 Vite가 화면을 내보내므로 없을 수 있다).
func Available(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "index.html"))
	return err == nil
}
