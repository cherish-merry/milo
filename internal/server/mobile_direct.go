package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/hostlink"
	"github.com/milo-dev/milo/internal/mobilelink"
)

// 手机 App 的连接（见 internal/mobilelink）：
//
//   - 同网直连：打开后电脑在局域网上开一个只收手机连接的端口；手机和电脑在同一局域网或同一 Tailscale
//     网络时直接连，不登录、不经 Milo Cloud。
//   - 经 Milo Cloud 中转：不在同一网络时，手机连 Milo Cloud，Milo Cloud 把密文转给这台电脑已有的那条
//     连接（见 mobile_access.go，要登录且订阅有效）。
//
// 两条路在手机和电脑之间都是同一层端到端加密，认的都是配对时发给手机的设备凭据；能用的接口也都是
// mobileRoutes 那一份白名单。配对要在电脑上出二维码，手机不能自己发起。

const (
	mobileDirectPort = 8768
	mobileLinkPath   = "/mobile/link"
)

type mobileDirectSettings struct {
	Enabled bool `json:"enabled"`
	// Port 是上次用的端口：尽量不变，手机记着的地址才一直有效。
	Port int `json:"port,omitempty"`
}

type mobileDirect struct {
	service *Service
	path    string

	mu       sync.Mutex
	loaded   bool
	settings mobileDirectSettings
	store    *mobilelink.Store
	listener net.Listener
	cancel   context.CancelFunc
	failure  string
}

func (s *Service) mobileDirect() *mobileDirect {
	s.mobileDirectOnce.Do(func() {
		s.mobileDirectState = &mobileDirect{service: s, path: filepath.Join(s.DataDir, "settings", "mobile-direct.json")}
	})
	return s.mobileDirectState
}

// links 返回配对和设备的存储，第一次用时读取或新建电脑的身份密钥。
func (d *mobileDirect) links() (*mobilelink.Store, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.store == nil {
		store, err := mobilelink.Open(filepath.Join(d.service.DataDir, "settings"))
		if err != nil {
			return nil, err
		}
		d.store = store
	}
	return d.store, nil
}

func (d *mobileDirect) load() {
	if d.loaded {
		return
	}
	d.loaded = true
	if data, err := os.ReadFile(d.path); err == nil {
		_ = json.Unmarshal(data, &d.settings)
	}
}

func (d *mobileDirect) save() error {
	if err := os.MkdirAll(filepath.Dir(d.path), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(d.settings, "", "  ")
	tmp := d.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.path)
}

// privateNetworkAddress 判断对端是不是本机、局域网或 Tailscale 地址；公网来的连接一律不接。
func privateNetworkAddress(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	_, tailscale, _ := net.ParseCIDR("100.64.0.0/10")
	_, tailscale6, _ := net.ParseCIDR("fd7a:115c:a1e0::/48")
	return tailscale.Contains(ip) || tailscale6.Contains(ip)
}

// mobileAddresses 列出手机可以用来连这台电脑的地址：局域网在前，Tailscale 在后。
func mobileAddresses() []string {
	var lan, tailnet []string
	_, tailscale, _ := net.ParseCIDR("100.64.0.0/10")
	interfaces, _ := net.Interfaces()
	for _, item := range interfaces {
		if item.Flags&net.FlagUp == 0 || item.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := item.Addrs()
		for _, address := range addresses {
			network, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ip := network.IP.To4()
			switch {
			case ip == nil:
			case tailscale.Contains(ip):
				tailnet = append(tailnet, ip.String())
			case ip.IsPrivate():
				lan = append(lan, ip.String())
			}
		}
	}
	return append(lan, tailnet...)
}

// start 在设置里开着时打开局域网入口；Milo 启动时和打开开关时调用。
func (d *mobileDirect) start() error {
	store, err := d.links()
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.load()
	if !d.settings.Enabled || d.listener != nil {
		return nil
	}
	first := d.settings.Port
	if first == 0 {
		first = mobileDirectPort
	}
	var listener net.Listener
	// 上次的端口被占了就往后找一个；换了端口后手机要靠中转或重新扫码找到新地址。
	for port := first; port < first+10; port++ {
		if listener, err = net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port)); err == nil {
			break
		}
	}
	if listener == nil {
		d.failure = "没能在局域网上打开端口：" + err.Error()
		return errors.New(d.failure)
	}
	d.failure = ""
	d.settings.Port = listener.Addr().(*net.TCPAddr).Port
	_ = d.save()
	ctx, cancel := context.WithCancel(context.Background())
	d.listener, d.cancel = listener, cancel
	api := d.service.mobileAppHandler()
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+mobileLinkPath, func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !privateNetworkAddress(net.ParseIP(host)) {
			http.NotFound(w, r)
			return
		}
		conn, err := hostlink.AcceptWS(w, r)
		if err != nil {
			return
		}
		if err := store.Serve(ctx, conn, api, mobileHostName()); err != nil && ctx.Err() == nil {
			log.Printf("mobile link (direct): %v", err)
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	return nil
}

func (d *mobileDirect) stop() {
	d.mu.Lock()
	cancel := d.cancel
	d.listener, d.cancel = nil, nil
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

type mobileDirectView struct {
	Enabled bool `json:"enabled"`
	// Port、Addresses 是手机直连用的端口和这台电脑的局域网 / Tailscale 地址。
	Port      int      `json:"port,omitempty"`
	Addresses []string `json:"addresses"`
	Message   string   `json:"message,omitempty"`
	// Relay 为真表示不在同一网络时可以经 Milo Cloud 中转（已登录、订阅有效、云端连接在线）。
	Relay   bool                `json:"relay"`
	Devices []mobilelink.Device `json:"devices"`
	Name    string              `json:"name"`
}

func (d *mobileDirect) view() mobileDirectView {
	view := mobileDirectView{Addresses: []string{}, Devices: []mobilelink.Device{}, Name: mobileHostName()}
	if store, err := d.links(); err == nil {
		view.Devices = store.Devices()
	} else {
		view.Message = err.Error()
	}
	d.mu.Lock()
	d.load()
	view.Enabled = d.settings.Enabled
	if d.listener != nil {
		view.Port = d.settings.Port
		view.Addresses = mobileAddresses()
	}
	if d.failure != "" {
		view.Message = d.failure
	}
	d.mu.Unlock()
	view.Relay = d.relayURL() != ""
	return view
}

// relayURL 是手机经 Milo Cloud 连这台电脑的地址；云端连接不在线时为空。
func (d *mobileDirect) relayURL() string {
	access := d.service.mobileAccess()
	access.mu.Lock()
	online, hostID, base := access.status == mobileStatusOnline, access.settings.HostID, access.relay
	access.mu.Unlock()
	if base == "" {
		base = serviceURL()
	}
	if !online || hostID == "" || base == "" {
		return ""
	}
	return "ws" + strings.TrimPrefix(base, "http") + "/api/mobile/link/" + hostID
}

// pairingOffer 是配对二维码的内容：电脑的名字和公钥、可以直连的地址、中转地址（有的话）和一次性配对码。
type pairingOffer struct {
	V         int      `json:"v"`
	Name      string   `json:"name"`
	Key       string   `json:"key"`
	Endpoints []string `json:"endpoints"`
	Relay     string   `json:"relay,omitempty"`
	Code      string   `json:"code"`
	Expires   int64    `json:"exp"`
}

func (d *mobileDirect) offer() (string, time.Time, error) {
	store, err := d.links()
	if err != nil {
		return "", time.Time{}, err
	}
	d.mu.Lock()
	port, listening := d.settings.Port, d.listener != nil
	d.mu.Unlock()
	offer := pairingOffer{V: 1, Name: mobileHostName(), Key: store.PublicKey(), Endpoints: []string{}, Relay: d.relayURL()}
	if listening {
		for _, address := range mobileAddresses() {
			offer.Endpoints = append(offer.Endpoints, fmt.Sprintf("ws://%s:%d%s", address, port, mobileLinkPath))
		}
	}
	if len(offer.Endpoints) == 0 && offer.Relay == "" {
		return "", time.Time{}, errors.New("现在没有手机能用的连接方式：请先打开「允许手机连接」，或登录 Milo Cloud 并打开中转")
	}
	code, expires := store.NewPairingCode()
	offer.Code, offer.Expires = code, expires.UnixMilli()
	data, _ := json.Marshal(offer)
	return "milo://pair?code=" + base64.RawURLEncoding.EncodeToString(data), expires, nil
}

func (s *Service) registerMobileDirect(mux *http.ServeMux) {
	direct := s.mobileDirect()
	mux.HandleFunc("GET /api/settings/mobile/direct", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, direct.view())
	})
	mux.HandleFunc("PUT /api/settings/mobile/direct", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		direct.mu.Lock()
		direct.load()
		direct.settings.Enabled = input.Enabled
		err := direct.save()
		direct.mu.Unlock()
		if err == nil && input.Enabled {
			err = direct.start()
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if !input.Enabled {
			direct.stop()
		}
		writeJSON(w, http.StatusOK, direct.view())
	})
	// 配对码相当于一把钥匙：只在电脑本机出，手机和别的页面拿不到。
	mux.HandleFunc("POST /api/settings/mobile/direct/pair", permissionLocalOnly(func(w http.ResponseWriter, r *http.Request) {
		if trustedMobileRequest(r) {
			writeError(w, http.StatusForbidden, errors.New("配对只能在电脑上发起"))
			return
		}
		link, expires, err := direct.offer()
		if err != nil {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"url": link, "expires_at": expires})
	}))
	mux.HandleFunc("DELETE /api/settings/mobile/direct/devices/{id}", func(w http.ResponseWriter, r *http.Request) {
		store, err := direct.links()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if _, err = store.Remove(r.PathValue("id")); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, direct.view())
	})
}

// mobileRelayHandler 处理经 Milo Cloud 转来的请求：手机 App 的加密通道（Milo Cloud 只搬运密文），
// 其余按原来的方式交给白名单（手机网页，过渡期保留）。
func (s *Service) mobileRelayHandler() http.Handler {
	api := s.mobileHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != mobileLinkPath {
			api.ServeHTTP(w, r)
			return
		}
		store, err := s.mobileDirect().links()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		if err := store.Serve(ctx, hostlink.NewFramedConn(r.Body, w, cancel), s.mobileAppHandler(), mobileHostName()); err != nil && r.Context().Err() == nil {
			log.Printf("mobile link (relay): %v", err)
		}
	})
}
