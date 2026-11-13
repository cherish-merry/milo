package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/flow"
)

const miloHubResponseLimit = 4 << 20

type miloHubPackage struct {
	Namespace string        `json:"namespace"`
	Name      string        `json:"name"`
	Version   string        `json:"version"`
	Digest    string        `json:"digest"`
	Flow      flow.FlowSpec `json:"flow"`
}

func (s *Service) registerMiloHub(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/milohub/settings", s.getMiloHubSettings)
	mux.HandleFunc("PUT /api/milohub/settings", s.putMiloHubSettings)
	mux.HandleFunc("GET /api/milohub/flows", s.listMiloHub)
	mux.HandleFunc("GET /api/milohub/flows/{namespace}/{name}/{version}", s.getMiloHub)
	mux.HandleFunc("POST /api/milohub/install", s.installMiloHub)
	mux.HandleFunc("POST /api/milohub/publish", s.publishMiloHub)
	mux.HandleFunc("DELETE /api/milohub/installed/{id}", s.deleteInstalledMiloHub)
}

func (s *Service) getMiloHub(w http.ResponseWriter, r *http.Request) {
	path := fmt.Sprintf("/api/v1/flows/%s/%s/%s", url.PathEscape(r.PathValue("namespace")), url.PathEscape(r.PathValue("name")), url.PathEscape(r.PathValue("version")))
	data, status, _, err := s.miloHubRequest(r.Context(), http.MethodGet, path, nil)
	if err != nil || status < 200 || status >= 300 {
		relayMiloHub(w, data, status, err)
		return
	}
	var envelope struct {
		Package miloHubPackage `json:"package"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		writeError(w, http.StatusBadGateway, errors.New("invalid MiloHub package"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flow": projectFlow(envelope.Package.Flow)})
}

func (s *Service) deleteInstalledMiloHub(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Confirmation string `json:"confirmation"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.Store.DeleteImportedFlow(r.PathValue("id"), input.Confirmation); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		writeError(w, status, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// miloHubTarget 返回生效的注册表地址与访问令牌（优先级见 docs/milohub.md）。
func (s *Service) miloHubTarget() (*url.URL, string, error) {
	settings, err := s.loadMiloHubSettings()
	if err != nil {
		return nil, "", err
	}
	if settings.URL == "" {
		return nil, "", errors.New("MiloHub is not configured")
	}
	u, err := url.Parse(settings.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, "", errors.New("MILOHUB_URL must be an HTTP(S) origin without credentials, query, or fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u, settings.Token, nil
}

// miloHubRequest 同时返回本次请求使用的注册表地址，调用方据此记录来源，避免请求后重新读取设置。
func (s *Service) miloHubRequest(ctx context.Context, method, path string, body []byte) ([]byte, int, string, error) {
	var reader io.Reader
	contentType := ""
	if body != nil {
		reader, contentType = bytes.NewReader(body), "application/json"
	}
	return s.miloHubCall(ctx, method, path, reader, contentType, 15*time.Second)
}

// miloHubCall 发送请求并读取不超过 miloHubResponseLimit 的 JSON 响应。
func (s *Service) miloHubCall(ctx context.Context, method, path string, body io.Reader, contentType string, timeout time.Duration) ([]byte, int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	response, registry, err := s.miloHubOpen(ctx, method, path, body, contentType)
	if err != nil {
		return nil, 0, "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, miloHubResponseLimit+1))
	if err != nil {
		return nil, response.StatusCode, "", err
	}
	if len(data) > miloHubResponseLimit {
		return nil, response.StatusCode, "", errors.New("MiloHub response is too large")
	}
	return data, response.StatusCode, registry, nil
}

// miloHubOpen 发出请求并把响应体交给调用方读取；超时由 ctx 控制，便于流式下载大文件。
func (s *Service) miloHubOpen(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, string, error) {
	base, token, err := s.miloHubTarget()
	if err != nil {
		return nil, "", err
	}
	u := *base
	if index := strings.IndexByte(path, '?'); index >= 0 {
		u.Path += path[:index]
		u.RawQuery = path[index+1:]
	} else {
		u.Path += path
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("MiloHub unavailable: %w", err)
	}
	return response, base.String(), nil
}

func relayMiloHub(w http.ResponseWriter, data []byte, status int, err error) {
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if status < 200 || status >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &failure) != nil || failure.Error == "" {
			failure.Error = "MiloHub request failed"
		}
		writeError(w, status, errors.New(failure.Error))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (s *Service) listMiloHub(w http.ResponseWriter, r *http.Request) {
	query := url.QueryEscape(strings.TrimSpace(r.URL.Query().Get("q")))
	data, status, _, err := s.miloHubRequest(r.Context(), http.MethodGet, "/api/v1/flows?q="+query, nil)
	relayMiloHub(w, data, status, err)
}

func (s *Service) installMiloHub(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Version   string `json:"version"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	path := fmt.Sprintf("/api/v1/flows/%s/%s/%s", url.PathEscape(input.Namespace), url.PathEscape(input.Name), url.PathEscape(input.Version))
	data, status, registry, err := s.miloHubRequest(r.Context(), http.MethodGet, path, nil)
	if err != nil || status < 200 || status >= 300 {
		relayMiloHub(w, data, status, err)
		return
	}
	var envelope struct {
		Package miloHubPackage `json:"package"`
	}
	if err = json.Unmarshal(data, &envelope); err != nil {
		writeError(w, 502, errors.New("invalid MiloHub package"))
		return
	}
	pkg := envelope.Package
	if pkg.Namespace != input.Namespace || pkg.Name != input.Name || pkg.Version != input.Version {
		writeError(w, 502, errors.New("MiloHub package identity mismatch"))
		return
	}
	if !flowPackageDigestMatches(pkg.Flow, pkg.Digest) {
		writeError(w, 502, errors.New("MiloHub package digest mismatch"))
		return
	}
	flows, err := s.Store.ListFlows()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	existing := localFlowForPackage(flows, registry, pkg.Namespace, pkg.Name)
	if existing != nil && existing.Source != nil && existing.Source.Digest == pkg.Digest {
		writeJSON(w, http.StatusOK, map[string]any{"flow": projectFlow(*existing), "updated": true})
		return
	}
	// 只有记录了同一注册表包来源的本地 Flow 才会升级为新修订；同名或同 ID 的其他 Flow 保持不变，安装为独立副本。
	if existing != nil {
		others := make([]flow.FlowSpec, 0, len(flows))
		for _, flow := range flows {
			if flow.ID != existing.ID {
				others = append(others, flow)
			}
		}
		_, pkg.Flow.Name = flow.UnusedIdentity(others, existing.ID, pkg.Flow.Name)
		pkg.Flow.ID, pkg.Flow.Revision = existing.ID, existing.Revision+1
	} else {
		pkg.Flow.ID, pkg.Flow.Name = flow.UnusedIdentity(flows, pkg.Namespace+"--"+pkg.Name, pkg.Flow.Name)
		pkg.Flow.Revision = 1
	}
	pkg.Flow.Source = &flow.FlowSource{Registry: registry, Namespace: pkg.Namespace, Name: pkg.Name, Version: pkg.Version, Digest: pkg.Digest}
	if err = s.Store.SaveFlow(pkg.Flow); err != nil {
		if errors.Is(err, flow.ErrFlowRevisionConflict) {
			writeError(w, 409, errors.New("the local Flow changed during installation; retry"))
			return
		}
		writeError(w, 400, err)
		return
	}
	writeJSON(w, 201, map[string]any{"flow": projectFlow(pkg.Flow), "updated": existing != nil})
}

// localFlowForPackage 只按记录的来源包身份（注册表、命名空间、名称）匹配本地 Flow。
func localFlowForPackage(flows []flow.FlowSpec, registry, namespace, name string) *flow.FlowSpec {
	var match *flow.FlowSpec
	for i := range flows {
		candidate := &flows[i]
		if candidate.Source == nil || candidate.Source.Registry != registry || candidate.Source.Namespace != namespace || candidate.Source.Name != name {
			continue
		}
		if match == nil || candidate.Revision > match.Revision || candidate.Revision == match.Revision && candidate.ID < match.ID {
			match = candidate
		}
	}
	return match
}

func flowPackageDigestMatches(spec flow.FlowSpec, expected string) bool {
	for _, marshal := range []func(flow.FlowSpec) ([]byte, error){flow.MarshalPackageJSON} {
		body, err := marshal(spec)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(body)
		if "sha256:"+hex.EncodeToString(sum[:]) == expected {
			return true
		}
	}
	return false
}

func (s *Service) publishMiloHub(w http.ResponseWriter, r *http.Request) {
	var input struct {
		FlowID  string `json:"flow_id"`
		Version string `json:"version"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	flows, err := s.Store.ListFlows()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	var spec flow.FlowSpec
	found := false
	for _, candidate := range flows {
		if candidate.ID == input.FlowID {
			spec, found = candidate, true
			break
		}
	}
	if !found {
		writeError(w, 404, os.ErrNotExist)
		return
	}
	var namespace, name string
	if spec.Source != nil {
		namespace, name = spec.Source.Namespace, spec.Source.Name
	} else {
		salt, saltErr := s.miloHubPublisherSalt()
		if saltErr != nil {
			writeError(w, 500, errors.New("MiloHub publisher identity unavailable"))
			return
		}
		namespace, name = "local", miloHubPackageName(spec.ID, salt)
	}
	published := spec
	published.Source = nil
	if strings.TrimSpace(published.Readme) == "" {
		published.Readme = fmt.Sprintf("# %s\n\n## 适用场景\n%s\n\n## 使用方式\n选择此 Flow，提供任务目标并启动。", published.Name, published.Summary)
	}
	payload, err := json.Marshal(map[string]any{"namespace": namespace, "name": name, "version": input.Version, "visibility": "public", "flow": published})
	if err != nil {
		writeError(w, 500, err)
		return
	}
	data, status, registry, requestErr := s.miloHubRequest(r.Context(), http.MethodPost, "/api/v1/flows", payload)
	if requestErr != nil || status < 200 || status >= 300 {
		relayMiloHub(w, data, status, requestErr)
		return
	}
	var envelope struct {
		Package miloHubPackage `json:"package"`
	}
	if err = json.Unmarshal(data, &envelope); err != nil || envelope.Package.Digest == "" {
		writeError(w, http.StatusBadGateway, errors.New("invalid MiloHub publish response"))
		return
	}
	source := &flow.FlowSource{Registry: registry, Namespace: namespace, Name: name, Version: input.Version, Digest: envelope.Package.Digest}
	associated, err := s.Store.EditFlow(spec.ID, flow.CatalogEdit{BaseRevision: spec.Revision, Source: source, Readme: &published.Readme})
	if err != nil {
		writeError(w, http.StatusConflict, fmt.Errorf("published but local association failed: %w", err))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"flow": projectFlow(associated)})
}

var flowSlugSeparator = regexp.MustCompile(`[^a-z0-9._-]+`)

// genericFlowSlug 匹配无法区分作者的包名：中文等非 ASCII 名称的本地 Flow 标识统一回落为 flow、flow-2……
var genericFlowSlug = regexp.MustCompile(`^flow(?:-[0-9]+)?$`)

// miloHubPackageName 先转小写再替换非法字符（否则 MyFlow 会变成 y-low）；
// 名称为空或过于通用时，用本机发布盐与本地 Flow ID 派生稳定且不与他人冲突的包名。
func miloHubPackageName(id, salt string) string {
	value := strings.Trim(flowSlugSeparator.ReplaceAllString(strings.ToLower(strings.TrimSpace(id)), "-"), "-._")
	if len(value) > 63 {
		value = strings.TrimRight(value[:63], "-._")
	}
	if value == "" || genericFlowSlug.MatchString(value) {
		sum := sha256.Sum256([]byte(salt + "\x00" + id))
		return "flow-" + hex.EncodeToString(sum[:6])
	}
	return value
}

// miloHubPublisherSalt 是本机安装首次发布时生成的随机值；本地 Flow ID 在不同用户之间可能相同，不能单独区分作者。
func (s *Service) miloHubPublisherSalt() (string, error) {
	path := filepath.Join(s.DataDir, "settings", "milohub-publisher")
	data, err := os.ReadFile(path)
	if value := strings.TrimSpace(string(data)); err == nil && value != "" {
		return value, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	raw := make([]byte, 16)
	if _, err = rand.Read(raw); err != nil {
		return "", err
	}
	value := hex.EncodeToString(raw)
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		err = os.WriteFile(path, []byte(value+"\n"), 0o600)
	}
	return value, err
}
