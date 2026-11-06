package executor

import (
	"bufio"
	"context"
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sort"
	"sync"
	"time"
)

// UpgradeProtocol 是 agentd 连接升级时使用的协议名。
const UpgradeProtocol = "milo-agent/1"

var devicePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

const (
	pingInterval = 20 * time.Second
	pingTimeout  = 10 * time.Second
)

// Hub 是远程模式的服务端：接受设备上 agentd 的连接，按设备名提供执行器。
// 空设备名仍是服务端本机，供服务端自己的数据目录使用。
type Hub struct {
	Token string
	Local Executor

	mu      sync.Mutex
	devices map[string]*device
	locks   *keyedMutex
}

type device struct {
	remote    *Remote
	info      Info
	connected time.Time
}

type DeviceStatus struct {
	Info
	ConnectedAt time.Time `json:"connected_at"`
}

func NewHub(token string, local Executor) *Hub {
	return &Hub{Token: token, Local: local, devices: map[string]*device{}, locks: newKeyedMutex()}
}

func (h *Hub) For(name string) (Executor, error) {
	if name == "" {
		return h.Local, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.devices[name]
	if !ok {
		return nil, fmt.Errorf("%w：%s", ErrDeviceOffline, name)
	}
	return d.remote, nil
}

func (h *Hub) Devices() []DeviceStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	items := []DeviceStatus{}
	for _, d := range h.devices {
		items = append(items, DeviceStatus{Info: d.info, ConnectedAt: d.connected})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Device < items[j].Device })
	return items
}

func (h *Hub) authorized(r *http.Request) bool {
	want := "Bearer " + h.Token
	got := r.Header.Get("Authorization")
	return h.Token != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// ServeHTTP 处理 agentd 的连接升级。连接由设备主动发起，设备不需要开放端口。
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Header.Get("Upgrade") != UpgradeProtocol {
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		return
	}
	name := r.Header.Get("X-Milo-Device")
	if !devicePattern.MatchString(name) {
		http.Error(w, "invalid device name", http.StatusBadRequest)
		return
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "connection upgrade unsupported", http.StatusInternalServerError)
		return
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	if _, err = buffered.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + UpgradeProtocol + "\r\nConnection: Upgrade\r\n\r\n"); err == nil {
		err = buffered.Flush()
	}
	if err != nil {
		conn.Close()
		return
	}
	h.attach(name, conn, buffered.Reader)
}

func (h *Hub) attach(name string, conn net.Conn, reader *bufio.Reader) {
	remote := newRemote(name, reader, conn, conn, h.locks)
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	info, err := remote.Info(ctx)
	cancel()
	if err != nil {
		remote.Close()
		return
	}
	h.mu.Lock()
	if previous, ok := h.devices[name]; ok {
		// 同名设备重连：旧连接上进行中的调用以离线失败，不迁移到新连接。
		previous.remote.Close()
	}
	h.devices[name] = &device{remote: remote, info: info, connected: time.Now()}
	h.mu.Unlock()
	go h.keepAlive(name, remote)
}

func (h *Hub) keepAlive(name string, remote *Remote) {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-remote.Done():
			h.detach(name, remote)
			return
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
			err := remote.call(ctx, methodPing, struct{}{}, nil)
			cancel()
			if err != nil {
				remote.Close()
			}
		}
	}
}

func (h *Hub) detach(name string, remote *Remote) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d, ok := h.devices[name]; ok && d.remote == remote {
		delete(h.devices, name)
	}
}
