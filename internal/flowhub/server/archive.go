package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/milo-dev/milo/internal/flowhub/registry"
)

// 技能包的接口（见 README）：列表与详情是 JSON，文件按名称下载，发布时请求体是 zip。

func (s Server) listArchives(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		items, err := s.Store.ListArchives(kind, r.URL.Query().Get("q"))
		if err != nil {
			failStore(w, r, err)
			return
		}
		write(w, 200, map[string]any{"packages": items})
	}
}

func (s Server) archiveVersions(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		items, err := s.Store.ArchiveVersions(kind, r.PathValue("namespace"), r.PathValue("name"))
		if err != nil {
			failStore(w, r, err)
			return
		}
		write(w, 200, map[string]any{"versions": items})
	}
}

func (s Server) publicArchive(kind string, w http.ResponseWriter, r *http.Request) (registry.ArchivePackage, bool) {
	pkg, err := s.Store.GetArchive(kind, r.PathValue("namespace"), r.PathValue("name"), r.PathValue("version"))
	if err == nil && pkg.Visibility != "public" {
		err = registry.ErrNotFound
	}
	if err != nil {
		failStore(w, r, err)
		return registry.ArchivePackage{}, false
	}
	return pkg, true
}

func (s Server) getArchive(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pkg, ok := s.publicArchive(kind, w, r); ok {
			write(w, 200, map[string]any{"package": pkg})
		}
	}
}

func (s Server) downloadArchiveFile(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pkg, ok := s.publicArchive(kind, w, r)
		if !ok {
			return
		}
		file, meta, err := s.Store.OpenArchiveFile(pkg, r.PathValue("file"))
		if err != nil {
			failStore(w, r, err)
			return
		}
		defer file.Close()
		// 包文件可能较大，慢网络下放宽本次响应的写超时。
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(15 * time.Minute))
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, pkg.Name+"-"+pkg.Version+"-"+meta.Name))
		w.Header().Set("X-Content-Digest", meta.Digest)
		http.ServeContent(w, r, "", pkg.Published, file)
	}
}

func (s Server) publishArchive(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorizePublish(w, r) {
			return
		}
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Minute))
		query := r.URL.Query()
		// 先落到临时文件再解析，较大的包不必整个放进内存。
		spool, err := os.CreateTemp("", "flowhub-upload-*.zip")
		if err != nil {
			failStore(w, r, err)
			return
		}
		defer os.Remove(spool.Name())
		_, err = io.Copy(spool, http.MaxBytesReader(w, r.Body, registry.ArchiveLimit[kind]))
		if closeErr := spool.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			status, tooLarge := 400, (*http.MaxBytesError)(nil)
			if errors.As(err, &tooLarge) {
				status = 413
			}
			fail(w, status, err)
			return
		}
		pkg, err := s.Store.PublishArchive(kind, query.Get("namespace"), query.Get("name"), query.Get("version"), query.Get("visibility"), spool.Name())
		if err != nil {
			failStore(w, r, err)
			return
		}
		write(w, 201, map[string]any{"package": pkg})
	}
}
