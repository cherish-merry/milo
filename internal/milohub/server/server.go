package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/milohub/registry"
)

type Server struct {
	Store        *registry.Store
	PublishToken string
	// OpenPublish 仅在未配置 PublishToken 时生效，允许任何人发布（-insecure-open-publish）。
	OpenPublish bool
}

func (s Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		write(w, 200, map[string]any{"ok": true, "service": "milohub"})
	})
	mux.HandleFunc("GET /api/v1/flows", s.list)
	mux.HandleFunc("GET /api/v1/flows/{namespace}/{name}/versions", s.versions)
	mux.HandleFunc("GET /api/v1/flows/{namespace}/{name}/{version}", s.get)
	mux.HandleFunc("GET /api/v1/flows/{namespace}/{name}/{version}/download", s.download)
	mux.HandleFunc("POST /api/v1/flows", s.publish)
	for _, kind := range []string{registry.KindSkill} {
		mux.HandleFunc("GET /api/v1/"+kind, s.listArchives(kind))
		mux.HandleFunc("GET /api/v1/"+kind+"/{namespace}/{name}/versions", s.archiveVersions(kind))
		mux.HandleFunc("GET /api/v1/"+kind+"/{namespace}/{name}/{version}", s.getArchive(kind))
		mux.HandleFunc("GET /api/v1/"+kind+"/{namespace}/{name}/{version}/files/{file}", s.downloadArchiveFile(kind))
		mux.HandleFunc("POST /api/v1/"+kind, s.publishArchive(kind))
	}
	mux.HandleFunc("GET /", index)
	return securityHeaders(mux)
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, status int, err error) {
	write(w, status, map[string]string{"error": err.Error()})
}

// failStore 只向客户端返回可公开的错误；存储层的路径和系统错误只写入服务端日志。
func failStore(w http.ResponseWriter, r *http.Request, err error) {
	var invalid registry.InvalidError
	switch {
	case errors.Is(err, registry.ErrNotFound):
		fail(w, 404, registry.ErrNotFound)
	case errors.Is(err, registry.ErrExists):
		fail(w, 409, registry.ErrExists)
	case errors.As(err, &invalid):
		fail(w, 400, invalid)
	default:
		log.Printf("milohub: %s %s: %v", r.Method, r.URL.Path, err)
		fail(w, 500, errors.New("internal MiloHub error"))
	}
}

func (s Server) list(w http.ResponseWriter, r *http.Request) {
	items, err := s.Store.List(r.URL.Query().Get("q"))
	if err != nil {
		failStore(w, r, err)
		return
	}
	write(w, 200, map[string]any{"flows": items})
}
func (s Server) versions(w http.ResponseWriter, r *http.Request) {
	items, err := s.Store.Versions(r.PathValue("namespace"), r.PathValue("name"))
	if err != nil {
		failStore(w, r, err)
		return
	}
	write(w, 200, map[string]any{"versions": items})
}
func (s Server) public(w http.ResponseWriter, r *http.Request) (registry.Package, bool) {
	pkg, err := s.Store.Get(r.PathValue("namespace"), r.PathValue("name"), r.PathValue("version"))
	if err == nil && pkg.Visibility != "public" {
		err = registry.ErrNotFound
	}
	if err != nil {
		failStore(w, r, err)
		return registry.Package{}, false
	}
	return pkg, true
}
func (s Server) get(w http.ResponseWriter, r *http.Request) {
	if pkg, ok := s.public(w, r); ok {
		write(w, 200, map[string]any{"package": pkg})
	}
}
func (s Server) download(w http.ResponseWriter, r *http.Request) {
	pkg, ok := s.public(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, pkg.Namespace+"-"+pkg.Name+"-"+pkg.Version+".json"))
	write(w, 200, pkg)
}

// bearerToken 严格解析 "Bearer <token>"：方案名不区分大小写，缺少方案名的裸令牌不被接受。
func bearerToken(header string) (string, bool) {
	scheme, token, ok := strings.Cut(header, " ")
	token = strings.TrimLeft(token, " ")
	return token, ok && strings.EqualFold(scheme, "Bearer") && token != ""
}

// authorizePublish 校验发布权限；未通过时已写好错误响应。
func (s Server) authorizePublish(w http.ResponseWriter, r *http.Request) bool {
	if s.PublishToken == "" && !s.OpenPublish {
		fail(w, 403, errors.New("publishing is disabled on this MiloHub: the operator must set MILOHUB_PUBLISH_TOKEN (or start it with -insecure-open-publish for local development)"))
		return false
	}
	if s.PublishToken != "" {
		provided, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(provided), []byte(s.PublishToken)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="milohub"`)
			fail(w, 401, errors.New("publish authorization required: configure the MiloHub token in Milo settings or MILOHUB_TOKEN"))
			return false
		}
	}
	return true
}

func (s Server) publish(w http.ResponseWriter, r *http.Request) {
	if !s.authorizePublish(w, r) {
		return
	}
	var input struct {
		Namespace  string        `json:"namespace"`
		Name       string        `json:"name"`
		Version    string        `json:"version"`
		Visibility string        `json:"visibility"`
		Flow       flow.FlowSpec `json:"flow"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		status, tooLarge := 400, (*http.MaxBytesError)(nil)
		if errors.As(err, &tooLarge) {
			status = 413
		}
		fail(w, status, err)
		return
	}
	pkg, err := s.Store.Publish(input.Namespace, input.Name, input.Version, input.Visibility, input.Flow)
	if err != nil {
		failStore(w, r, err)
		return
	}
	write(w, 201, map[string]any{"package": pkg})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; object-src 'none'; base-uri 'none'")
		next.ServeHTTP(w, r)
	})
}
