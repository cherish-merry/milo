package mobilelink

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/hostlink"
)

// phone 是测试里的手机一侧：按协议握手、发第一条消息，之后在加密通道上用 hostlink 发请求。
type phone struct {
	conn    hostlink.MessageConn
	reply   map[string]any
	session *hostlink.Session
	// wire 记下线上实际传的每条消息，用来确认看不到明文。
	wire [][]byte
	mu   sync.Mutex
}

type recordingConn struct {
	hostlink.MessageConn
	phone *phone
}

func (c *recordingConn) note(data []byte) {
	c.phone.mu.Lock()
	c.phone.wire = append(c.phone.wire, append([]byte(nil), data...))
	c.phone.mu.Unlock()
}
func (c *recordingConn) ReadMessage() (int, []byte, error) {
	kind, data, err := c.MessageConn.ReadMessage()
	if err == nil {
		c.note(data)
	}
	return kind, data, err
}
func (c *recordingConn) WriteMessage(kind int, data []byte) error {
	c.note(data)
	return c.MessageConn.WriteMessage(kind, data)
}

// connect 握手并发出第一条消息（配对或认证）；hostKey 是二维码里的电脑公钥。
func connect(raw hostlink.MessageConn, hostKey string, first map[string]any) (*phone, error) {
	p := &phone{}
	conn := &recordingConn{MessageConn: raw, phone: p}
	p.conn = conn
	hostPublic, err := base64.StdEncoding.DecodeString(hostKey)
	if err != nil {
		return nil, err
	}
	private, _ := ecdh.X25519().GenerateKey(rand.Reader)
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	hello, _ := json.Marshal(map[string]any{"type": "hello", "v": 1, "key": base64.StdEncoding.EncodeToString(private.PublicKey().Bytes()), "nonce": base64.StdEncoding.EncodeToString(nonce)})
	if err = conn.WriteMessage(hostlink.TextMessage, hello); err != nil {
		return nil, err
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		return nil, err
	}
	var ready struct{ Type, Nonce string }
	if json.Unmarshal(data, &ready) != nil || ready.Type != "ready" {
		return nil, errors.New("no ready")
	}
	hostNonce := decode32(ready.Nonce)
	peer, err := ecdh.X25519().NewPublicKey(hostPublic)
	if err != nil {
		return nil, err
	}
	shared, err := private.ECDH(peer)
	if err != nil {
		return nil, err
	}
	toHostKey, toPhoneKey, err := deriveKeys(shared, hostPublic, private.PublicKey().Bytes(), nonce, hostNonce)
	if err != nil {
		return nil, err
	}
	outgoing, _ := newCipherState(toHostKey)
	incoming, _ := newCipherState(toPhoneKey)
	message, _ := json.Marshal(first)
	if err = conn.WriteMessage(hostlink.BinaryMessage, outgoing.seal(message)); err != nil {
		return nil, err
	}
	_, data, err = conn.ReadMessage()
	if err != nil {
		return nil, err
	}
	plain, err := incoming.open(data)
	if err != nil {
		return nil, fmt.Errorf("cannot open the reply: %w", err)
	}
	_ = json.Unmarshal(plain, &p.reply)
	if p.reply["type"] == "error" {
		return p, ErrUnauthorized
	}
	local, remote := net.Pipe()
	go func() {
		defer remote.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			plain, err := incoming.open(data)
			if err != nil {
				return
			}
			if _, err = remote.Write(plain); err != nil {
				return
			}
		}
	}()
	go func() {
		defer conn.Close()
		buffer := make([]byte, 64<<10)
		for {
			n, err := remote.Read(buffer)
			if n > 0 && conn.WriteMessage(hostlink.BinaryMessage, outgoing.seal(buffer[:n])) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}()
	p.session = hostlink.NewSession(local, nil)
	go func() { _ = p.session.Run() }()
	return p, nil
}

func (p *phone) get(t *testing.T, path string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	response, err := p.session.Do(ctx, "GET", path, nil, nil)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return response.Status, string(data)
}

// host 起一台「电脑」：一个只收手机连接的 WebSocket 入口。
func host(t *testing.T, dir string) (*Store, string) {
	t.Helper()
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "secret task list for %s", r.URL.Path)
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := hostlink.AcceptWS(w, r)
		if err != nil {
			return
		}
		_ = store.Serve(r.Context(), conn, api, "书房的 Mac")
	}))
	t.Cleanup(server.Close)
	return store, "ws" + strings.TrimPrefix(server.URL, "http")
}

func dial(t *testing.T, endpoint string) hostlink.MessageConn {
	t.Helper()
	conn, err := hostlink.DialWS(endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

var testDevice = map[string]any{"id": "device-0001", "name": "Pixel 9", "platform": "android"}

// 配对码换设备凭据；之后凭设备凭据重连；通道里的请求照常，线上看不到明文。
func TestPairThenReconnectOverAnEncryptedChannel(t *testing.T) {
	dir := t.TempDir()
	store, endpoint := host(t, dir)
	code, expires := store.NewPairingCode()
	if time.Until(expires) < 9*time.Minute {
		t.Fatalf("pairing code expires too soon: %v", expires)
	}
	p, err := connect(dial(t, endpoint), store.PublicKey(), map[string]any{"type": "pair", "code": code, "device": testDevice})
	if err != nil {
		t.Fatal(err)
	}
	token, _ := p.reply["token"].(string)
	if p.reply["type"] != "paired" || !strings.HasPrefix(token, "mdt-") || p.reply["host"].(map[string]any)["name"] != "书房的 Mac" {
		t.Fatalf("pair reply %v", p.reply)
	}
	if status, body := p.get(t, "/api/tasks"); status != 200 || body != "secret task list for /api/tasks" {
		t.Fatalf("request over the channel: %d %q", status, body)
	}
	p.mu.Lock()
	for _, message := range p.wire[2:] {
		if strings.Contains(string(message), "secret") || strings.Contains(string(message), "/api/tasks") || strings.Contains(string(message), token) || strings.Contains(string(message), code) {
			t.Fatalf("plaintext on the wire: %q", message)
		}
	}
	p.mu.Unlock()
	devices := store.Devices()
	if len(devices) != 1 || devices[0].Name != "Pixel 9" || devices[0].Online != 1 || devices[0].TokenSHA256 != "" {
		t.Fatalf("devices %+v", devices)
	}
	// 配对码只能用一次。
	if _, err = connect(dial(t, endpoint), store.PublicKey(), map[string]any{"type": "pair", "code": code, "device": map[string]any{"id": "device-0002", "name": "x"}}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("a used pairing code paired again: %v", err)
	}
	again, err := connect(dial(t, endpoint), store.PublicKey(), map[string]any{"type": "auth", "token": token})
	if err != nil || again.reply["type"] != "ok" {
		t.Fatalf("reconnect with the device token: %v %v", err, again)
	}
	if status, _ := again.get(t, "/api/stream"); status != 200 {
		t.Fatalf("request after reconnect: %d", status)
	}
	// 重启后身份和配对都还在。
	reopened, err := Open(dir)
	if err != nil || reopened.PublicKey() != store.PublicKey() {
		t.Fatalf("identity changed after reopening: %v", err)
	}
	if _, err = reopened.authenticate(token); err != nil {
		t.Fatalf("device forgotten after reopening: %v", err)
	}
}

// 没配对、凭据不对、配对码过期的都进不来；拿错电脑公钥的手机算不出密钥。
func TestUnpairedPhonesAreRefused(t *testing.T) {
	store, endpoint := host(t, t.TempDir())
	for name, first := range map[string]map[string]any{
		"wrong token": {"type": "auth", "token": "mdt-nope"},
		"wrong code":  {"type": "pair", "code": "nope", "device": testDevice},
		"no type":     {"hello": "there"},
	} {
		if p, err := connect(dial(t, endpoint), store.PublicKey(), first); !errors.Is(err, ErrUnauthorized) || p.reply["code"] != "unauthorized" {
			t.Fatalf("%s: err=%v reply=%v", name, err, p)
		}
	}
	now := time.Now()
	store.now = func() time.Time { return now }
	code, _ := store.NewPairingCode()
	now = now.Add(PairingTTL + time.Second)
	if _, err := connect(dial(t, endpoint), store.PublicKey(), map[string]any{"type": "pair", "code": code, "device": testDevice}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("an expired pairing code paired: %v", err)
	}
	other, _ := ecdh.X25519().GenerateKey(rand.Reader)
	code, _ = store.NewPairingCode()
	if _, err := connect(dial(t, endpoint), base64.StdEncoding.EncodeToString(other.PublicKey().Bytes()), map[string]any{"type": "pair", "code": code, "device": testDevice}); err == nil {
		t.Fatal("a phone holding the wrong host key got through")
	}
	if len(store.Devices()) != 0 {
		t.Fatalf("devices registered by refused phones: %+v", store.Devices())
	}
}

// 在电脑上移除一台手机：它正在进行的连接立刻断开，凭据不再有效，别的手机不受影响。
func TestRemovingADeviceCutsItOff(t *testing.T) {
	store, endpoint := host(t, t.TempDir())
	pairOne := func(id string) (*phone, string) {
		code, _ := store.NewPairingCode()
		p, err := connect(dial(t, endpoint), store.PublicKey(), map[string]any{"type": "pair", "code": code, "device": map[string]any{"id": id, "name": id}})
		if err != nil {
			t.Fatal(err)
		}
		return p, p.reply["token"].(string)
	}
	first, firstToken := pairOne("device-first")
	second, _ := pairOne("device-second")
	if found, err := store.Remove("device-first"); !found || err != nil {
		t.Fatalf("remove: %v %v", found, err)
	}
	select {
	case <-first.session.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the removed phone stayed connected")
	}
	if _, err := connect(dial(t, endpoint), store.PublicKey(), map[string]any{"type": "auth", "token": firstToken}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("the removed phone signed back in: %v", err)
	}
	if status, _ := second.get(t, "/api/tasks"); status != 200 {
		t.Fatalf("the other phone was affected: %d", status)
	}
	if devices := store.Devices(); len(devices) != 1 || devices[0].ID != "device-second" || store.Online() != 1 {
		t.Fatalf("devices %+v online %d", devices, store.Online())
	}
}

// 被改动或重放的密文解不开。
func TestTamperedAndReplayedMessagesAreRejected(t *testing.T) {
	key := make([]byte, 32)
	sender, _ := newCipherState(key)
	receiver, _ := newCipherState(key)
	first, second := sender.seal([]byte("one")), sender.seal([]byte("two"))
	if plain, err := receiver.open(first); err != nil || string(plain) != "one" {
		t.Fatalf("open: %q %v", plain, err)
	}
	if _, err := receiver.open(first); err == nil {
		t.Fatal("a replayed message opened")
	}
	tampered := append([]byte(nil), second...)
	tampered[0] ^= 1
	fresh, _ := newCipherState(key)
	_, _ = fresh.open(first)
	if _, err := fresh.open(tampered); err == nil {
		t.Fatal("a tampered message opened")
	}
}
