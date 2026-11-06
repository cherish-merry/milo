package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// flowHubSettings 是设置文件内容（0600）；令牌只写入，不经接口返回。
type flowHubSettings struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

// flowHubSettingsView 是接口返回的设置：url 为设置文件中的地址，env_url/env_token 说明留空时回退的环境变量，
// default_url 是两者都留空时使用的内置地址。
type flowHubSettingsView struct {
	URL        string `json:"url"`
	TokenSet   bool   `json:"token_set"`
	EnvURL     string `json:"env_url,omitempty"`
	EnvToken   bool   `json:"env_token,omitempty"`
	DefaultURL string `json:"default_url,omitempty"`
}

// builtinFlowHubURL 由打包脚本通过 -ldflags -X 注入（MILO_FLOWHUB_URL），客户端不用配置就能从 FlowHub 安装技能。
var builtinFlowHubURL string

func (s *Service) flowHubSettingsPath() string {
	return filepath.Join(s.DataDir, "settings", "flowhub.json")
}

func validateFlowHubURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("FlowHub URL must be an HTTP(S) origin without credentials, query, or fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String(), nil
}

// flowHubOrigin 用于判断已保存令牌是否仍指向同一主机。
func flowHubOrigin(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// readFlowHubSettings 返回设置文件原样内容，文件不存在视为全部留空；没有地址的令牌无效，避免发往环境变量指向的其他主机。
func (s *Service) readFlowHubSettings() (flowHubSettings, error) {
	data, err := os.ReadFile(s.flowHubSettingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return flowHubSettings{}, nil
	}
	if err != nil {
		return flowHubSettings{}, err
	}
	var settings flowHubSettings
	if json.Unmarshal(data, &settings) != nil {
		return flowHubSettings{}, errors.New("invalid FlowHub settings")
	}
	if settings.URL, err = validateFlowHubURL(settings.URL); err != nil {
		return flowHubSettings{}, err
	}
	if settings.Token = strings.TrimSpace(settings.Token); settings.URL == "" {
		settings.Token = ""
	}
	return settings, nil
}

// loadFlowHubSettings 返回生效设置：设置文件中的非空字段优先，留空时分别回退到 FLOWHUB_URL、FLOWHUB_TOKEN；
// 地址仍为空时使用内置地址。
func (s *Service) loadFlowHubSettings() (flowHubSettings, error) {
	settings, err := s.readFlowHubSettings()
	if err != nil {
		return flowHubSettings{}, err
	}
	if settings.URL == "" {
		if settings.URL, err = validateFlowHubURL(os.Getenv("FLOWHUB_URL")); err != nil {
			return flowHubSettings{}, err
		}
	}
	if settings.URL == "" {
		settings.URL, _ = validateFlowHubURL(builtinFlowHubURL)
	}
	if settings.Token == "" {
		settings.Token = strings.TrimSpace(os.Getenv("FLOWHUB_TOKEN"))
	}
	return settings, nil
}

func flowHubView(settings flowHubSettings) flowHubSettingsView {
	view := flowHubSettingsView{URL: settings.URL, TokenSet: settings.Token != "", EnvToken: strings.TrimSpace(os.Getenv("FLOWHUB_TOKEN")) != ""}
	view.EnvURL, _ = validateFlowHubURL(os.Getenv("FLOWHUB_URL"))
	view.DefaultURL, _ = validateFlowHubURL(builtinFlowHubURL)
	return view
}

func (s *Service) getFlowHubSettings(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, err := s.readFlowHubSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("FlowHub settings unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, flowHubView(settings))
}

func (s *Service) putFlowHubSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		URL        string `json:"url"`
		Token      string `json:"token,omitempty"`
		ClearToken bool   `json:"clear_token,omitempty"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil {
		writeError(w, http.StatusBadRequest, errors.New("invalid FlowHub settings request"))
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		writeError(w, http.StatusBadRequest, errors.New("invalid FlowHub settings request"))
		return
	}
	value, err := validateFlowHubURL(input.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	token := strings.TrimSpace(input.Token)
	if token != "" && input.ClearToken {
		writeError(w, http.StatusBadRequest, errors.New("token and clear_token are mutually exclusive"))
		return
	}
	if token != "" && value == "" {
		writeError(w, http.StatusBadRequest, errors.New("a FlowHub token can only be saved together with a FlowHub URL"))
		return
	}
	if strings.ContainsAny(token, "\r\n") {
		writeError(w, http.StatusBadRequest, errors.New("invalid FlowHub token"))
		return
	}
	previous, err := s.readFlowHubSettings()
	if err != nil {
		previous = flowHubSettings{}
	}
	next := flowHubSettings{URL: value, Token: token}
	// 留空保留原令牌；地址换到其他主机时丢弃，令牌不会被发往新主机。
	if next.Token == "" && !input.ClearToken && value != "" && flowHubOrigin(previous.URL) == flowHubOrigin(value) {
		next.Token = previous.Token
	}
	if err = os.MkdirAll(filepath.Dir(s.flowHubSettingsPath()), 0o700); err == nil {
		var data []byte
		data, err = json.Marshal(next)
		if err == nil {
			err = writeFlowHubSettingsFile(s.flowHubSettingsPath(), data)
		}
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("FlowHub settings unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, flowHubView(next))
}

// writeFlowHubSettingsFile 原子替换设置文件并保证权限为 0600（os.WriteFile 不会收紧已存在文件的权限）。
func writeFlowHubSettingsFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".flowhub-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err = file.Chmod(0o600); err == nil {
		if _, err = file.Write(data); err == nil {
			err = file.Sync()
		}
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
