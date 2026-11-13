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

// miloHubSettings 是设置文件内容（0600）；令牌只写入，不经接口返回。
type miloHubSettings struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

// miloHubSettingsView 是接口返回的设置：url 为设置文件中的地址，env_url/env_token 说明留空时回退的环境变量，
// default_url 是两者都留空时使用的内置地址。
type miloHubSettingsView struct {
	URL        string `json:"url"`
	TokenSet   bool   `json:"token_set"`
	EnvURL     string `json:"env_url,omitempty"`
	EnvToken   bool   `json:"env_token,omitempty"`
	DefaultURL string `json:"default_url,omitempty"`
}

// builtinMiloHubURL 由打包脚本通过 -ldflags -X 注入（MILO_MILOHUB_URL），客户端不用配置就能从 MiloHub 安装技能。
var builtinMiloHubURL string

func (s *Service) miloHubSettingsPath() string {
	return filepath.Join(s.DataDir, "settings", "milohub.json")
}

func validateMiloHubURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("MiloHub URL must be an HTTP(S) origin without credentials, query, or fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String(), nil
}

// miloHubOrigin 用于判断已保存令牌是否仍指向同一主机。
func miloHubOrigin(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// readMiloHubSettings 返回设置文件原样内容，文件不存在视为全部留空；没有地址的令牌无效，避免发往环境变量指向的其他主机。
func (s *Service) readMiloHubSettings() (miloHubSettings, error) {
	data, err := os.ReadFile(s.miloHubSettingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return miloHubSettings{}, nil
	}
	if err != nil {
		return miloHubSettings{}, err
	}
	var settings miloHubSettings
	if json.Unmarshal(data, &settings) != nil {
		return miloHubSettings{}, errors.New("invalid MiloHub settings")
	}
	if settings.URL, err = validateMiloHubURL(settings.URL); err != nil {
		return miloHubSettings{}, err
	}
	if settings.Token = strings.TrimSpace(settings.Token); settings.URL == "" {
		settings.Token = ""
	}
	return settings, nil
}

// loadMiloHubSettings 返回生效设置：设置文件中的非空字段优先，留空时分别回退到 MILOHUB_URL、MILOHUB_TOKEN；
// 地址仍为空时使用内置地址。
func (s *Service) loadMiloHubSettings() (miloHubSettings, error) {
	settings, err := s.readMiloHubSettings()
	if err != nil {
		return miloHubSettings{}, err
	}
	if settings.URL == "" {
		if settings.URL, err = validateMiloHubURL(os.Getenv("MILOHUB_URL")); err != nil {
			return miloHubSettings{}, err
		}
	}
	if settings.URL == "" {
		settings.URL, _ = validateMiloHubURL(builtinMiloHubURL)
	}
	if settings.Token == "" {
		settings.Token = strings.TrimSpace(os.Getenv("MILOHUB_TOKEN"))
	}
	return settings, nil
}

func miloHubView(settings miloHubSettings) miloHubSettingsView {
	view := miloHubSettingsView{URL: settings.URL, TokenSet: settings.Token != "", EnvToken: strings.TrimSpace(os.Getenv("MILOHUB_TOKEN")) != ""}
	view.EnvURL, _ = validateMiloHubURL(os.Getenv("MILOHUB_URL"))
	view.DefaultURL, _ = validateMiloHubURL(builtinMiloHubURL)
	return view
}

func (s *Service) getMiloHubSettings(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, err := s.readMiloHubSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("MiloHub settings unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, miloHubView(settings))
}

func (s *Service) putMiloHubSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		URL        string `json:"url"`
		Token      string `json:"token,omitempty"`
		ClearToken bool   `json:"clear_token,omitempty"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil {
		writeError(w, http.StatusBadRequest, errors.New("invalid MiloHub settings request"))
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		writeError(w, http.StatusBadRequest, errors.New("invalid MiloHub settings request"))
		return
	}
	value, err := validateMiloHubURL(input.URL)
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
		writeError(w, http.StatusBadRequest, errors.New("a MiloHub token can only be saved together with a MiloHub URL"))
		return
	}
	if strings.ContainsAny(token, "\r\n") {
		writeError(w, http.StatusBadRequest, errors.New("invalid MiloHub token"))
		return
	}
	previous, err := s.readMiloHubSettings()
	if err != nil {
		previous = miloHubSettings{}
	}
	next := miloHubSettings{URL: value, Token: token}
	// 留空保留原令牌；地址换到其他主机时丢弃，令牌不会被发往新主机。
	if next.Token == "" && !input.ClearToken && value != "" && miloHubOrigin(previous.URL) == miloHubOrigin(value) {
		next.Token = previous.Token
	}
	if err = os.MkdirAll(filepath.Dir(s.miloHubSettingsPath()), 0o700); err == nil {
		var data []byte
		data, err = json.Marshal(next)
		if err == nil {
			err = writeMiloHubSettingsFile(s.miloHubSettingsPath(), data)
		}
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("MiloHub settings unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, miloHubView(next))
}

// writeMiloHubSettingsFile 原子替换设置文件并保证权限为 0600（os.WriteFile 不会收紧已存在文件的权限）。
func writeMiloHubSettingsFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".milohub-*.tmp")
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
