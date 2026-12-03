// Package mobilelink 是手机 App 和电脑之间的配对与端到端加密。
//
// 手机扫电脑上的配对二维码，拿到电脑的地址、公钥和一次性配对码；之后无论是同一局域网里直连电脑，
// 还是不在同一网络时经 Milo Cloud 中转，手机和电脑之间都先做一次密钥交换，再只传加密后的内容：
// 局域网里用明文连接也不会泄露，Milo Cloud 只看得到密文。
//
// 握手（JSON 文本消息）：
//
//	手机 → 电脑  {"type":"hello","v":1,"key":<手机这次连接的临时公钥>,"nonce":<32 字节随机数>}
//	电脑 → 手机  {"type":"ready","v":1,"nonce":<32 字节随机数>}
//
// 双方用 X25519（手机临时私钥 × 电脑长期公钥）得到共享秘密，经 HKDF-SHA256 派生出两个方向各自的
// AES-256-GCM 密钥；每个方向的消息按从 0 开始的计数器作随机数，收到的计数器必须连续，重放和乱序都会被拒。
// 只有持有电脑私钥的一方才能算出密钥，所以手机据此确认连上的是二维码里的那台电脑。
//
// 之后是加密的二进制消息。第一条由手机发：配对（用一次性配对码换长期设备凭据）或认证（出示设备凭据）；
// 通过后，加密通道里跑 hostlink 的帧，电脑按 handler（只含允许手机使用的接口）处理请求。
package mobilelink

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/hostlink"
)

const (
	// PairingTTL 是配对码的有效期；配对码只能用一次。
	PairingTTL = 10 * time.Minute
	maxCodes   = 5
	// MaxDevices 是一台电脑最多配对的手机数。
	MaxDevices = 16
	// handshakeTimeout 内没有完成握手和认证的连接会被关掉。
	handshakeTimeout = 15 * time.Second

	saltLabel = "milo-mobile/v1/salt\x00"
	infoLabel = "milo-mobile/v1/session\x00"

	// CloseUnauthorized 是凭据无效时的 WebSocket 关闭码：手机据此回到配对页，而不是一直重连。
	CloseUnauthorized = 4001
)

// ErrUnauthorized 表示配对码或设备凭据无效。
var ErrUnauthorized = errors.New("pairing code or device token is not valid")

// Device 是一台已配对的手机。
type Device struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Platform string    `json:"platform,omitempty"`
	Created  time.Time `json:"created_at"`
	LastSeen time.Time `json:"last_seen_at,omitzero"`
	// TokenSHA256 是设备凭据的摘要；凭据本身只在配对成功时发给手机一次。
	TokenSHA256 string `json:"token_sha256"`
	// Online 是这台手机现在的连接数（不写入文件）。
	Online int `json:"online,omitempty"`
	// PushToken 是这台手机收系统通知用的地址，手机登记后才有；PushPlatform 是 ios 或 android。
	PushToken    string `json:"push_token,omitempty"`
	PushPlatform string `json:"push_platform,omitempty"`
}

// DeviceHeader 是加密通道里每个请求带的手机编号：由电脑在认证后填上，手机自己改不了。
const DeviceHeader = "X-Milo-Device"

// PushTarget 是一台手机收系统通知的地址。
type PushTarget struct {
	Token    string `json:"token"`
	Platform string `json:"platform,omitempty"`
}

// SetPush 记下（或清掉）一台手机收系统通知的地址。
func (s *Store) SetPush(deviceID, token, platform string) error {
	if len(token) > 512 {
		return errors.New("push token too long")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.devices {
		if s.devices[i].ID == deviceID {
			if s.devices[i].PushToken == token {
				return nil
			}
			s.devices[i].PushToken, s.devices[i].PushPlatform = token, cleanName(platform, "")
			return s.save()
		}
	}
	return ErrUnauthorized
}

// PushTargets 列出登记了通知地址的手机。
func (s *Store) PushTargets() []PushTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	var targets []PushTarget
	for _, item := range s.devices {
		if item.PushToken != "" {
			targets = append(targets, PushTarget{Token: item.PushToken, Platform: item.PushPlatform})
		}
	}
	return targets
}

type pendingCode struct {
	hash    string
	expires time.Time
}

type diskState struct {
	// PrivateKey 是电脑的长期 X25519 私钥；公钥写在配对二维码里。
	PrivateKey string   `json:"private_key"`
	Devices    []Device `json:"devices"`
}

// Store 保存电脑的身份密钥和已配对的手机（<目录>/mobile-link.json，权限 0600）。
type Store struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	private *ecdh.PrivateKey
	devices []Device
	codes   []pendingCode
	// live 是每台手机正在进行的连接，移除手机时逐个断开。
	live map[string]map[*context.CancelFunc]struct{}
}

// Open 读取或新建电脑的身份。
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "mobile-link.json"), now: time.Now, live: map[string]map[*context.CancelFunc]struct{}{}}
	var disk diskState
	if data, err := os.ReadFile(s.path); err == nil {
		if err = json.Unmarshal(data, &disk); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if raw, err := base64.StdEncoding.DecodeString(disk.PrivateKey); err == nil && len(raw) == 32 {
		s.private, _ = ecdh.X25519().NewPrivateKey(raw)
	}
	s.devices = disk.Devices
	if s.private == nil {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		s.private = key
		// 换了身份，旧的配对都不再成立。
		s.devices = nil
		if err = s.save(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// save 写文件；调用方持有 s.mu（Open 里还没有并发）。
func (s *Store) save() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	devices := make([]Device, len(s.devices))
	copy(devices, s.devices)
	for i := range devices {
		devices[i].Online = 0
	}
	data, _ := json.MarshalIndent(diskState{PrivateKey: base64.StdEncoding.EncodeToString(s.private.Bytes()), Devices: devices}, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// PublicKey 是电脑的公钥（base64），写进配对二维码。
func (s *Store) PublicKey() string {
	return base64.StdEncoding.EncodeToString(s.private.PublicKey().Bytes())
}

func hashSecret(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func randomSecret(prefix string) string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return prefix + base64.RawURLEncoding.EncodeToString(raw)
}

// NewPairingCode 生成一个一次性配对码。
func (s *Store) NewPairingCode() (string, time.Time) {
	code := randomSecret("")
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.codes[:0]
	for _, item := range s.codes {
		if now.Before(item.expires) {
			kept = append(kept, item)
		}
	}
	s.codes = kept
	if len(s.codes) >= maxCodes {
		s.codes = s.codes[len(s.codes)-maxCodes+1:]
	}
	expires := now.Add(PairingTTL)
	s.codes = append(s.codes, pendingCode{hash: hashSecret(code), expires: expires})
	return code, expires
}

// Devices 列出已配对的手机，最近用过的在前。
func (s *Store) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]Device, len(s.devices))
	copy(items, s.devices)
	for i := range items {
		items[i].Online = len(s.live[items[i].ID])
		items[i].TokenSHA256 = ""
		// 通知地址不给界面，只告诉它登没登记。
		if items[i].PushToken != "" {
			items[i].PushToken = "registered"
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].LastSeen.After(items[j].LastSeen) })
	return items
}

// Remove 移除一台手机：它的凭据立即失效，正在进行的连接被断开。
func (s *Store) Remove(id string) (bool, error) {
	s.mu.Lock()
	found := false
	kept := s.devices[:0]
	for _, item := range s.devices {
		if item.ID == id {
			found = true
			continue
		}
		kept = append(kept, item)
	}
	s.devices = kept
	var cancels []*context.CancelFunc
	for cancel := range s.live[id] {
		cancels = append(cancels, cancel)
	}
	delete(s.live, id)
	var err error
	if found {
		err = s.save()
	}
	s.mu.Unlock()
	for _, cancel := range cancels {
		(*cancel)()
	}
	return found, err
}

// Online 是现在连着的手机连接数。
func (s *Store) Online() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, set := range s.live {
		total += len(set)
	}
	return total
}

func cleanName(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" || !utf8.ValidString(value) {
		return fallback
	}
	if runes := []rune(value); len(runes) > 60 {
		value = string(runes[:60])
	}
	return value
}

// pair 用一次性配对码登记一台手机，返回它的长期凭据。
func (s *Store) pair(code, id, name, platform string) (Device, string, error) {
	if len(id) < 8 || len(id) > 64 || strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) {
		return Device{}, "", ErrUnauthorized
	}
	hash, now := hashSecret(code), s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	matched := -1
	for i, item := range s.codes {
		if subtle.ConstantTimeCompare([]byte(item.hash), []byte(hash)) == 1 && now.Before(item.expires) {
			matched = i
		}
	}
	if matched < 0 {
		return Device{}, "", ErrUnauthorized
	}
	s.codes = append(s.codes[:matched], s.codes[matched+1:]...)
	token := randomSecret("mdt-")
	device := Device{ID: id, Name: cleanName(name, "手机"), Platform: cleanName(platform, ""), Created: now, LastSeen: now, TokenSHA256: hashSecret(token)}
	kept := s.devices[:0]
	for _, item := range s.devices {
		// 同一台手机重新配对：换成新的凭据。
		if item.ID != id {
			kept = append(kept, item)
		}
	}
	if len(kept) >= MaxDevices {
		return Device{}, "", errors.New("这台电脑配对的手机已经到上限，请先移除不用的")
	}
	s.devices = append(kept, device)
	if err := s.save(); err != nil {
		return Device{}, "", err
	}
	return device, token, nil
}

// authenticate 按设备凭据认出手机。
func (s *Store) authenticate(token string) (Device, error) {
	hash, now := hashSecret(token), s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.devices {
		if subtle.ConstantTimeCompare([]byte(s.devices[i].TokenSHA256), []byte(hash)) == 1 {
			// 最后使用时间只在隔了一阵之后才落盘，免得每次重连都写文件。
			if now.Sub(s.devices[i].LastSeen) > 10*time.Minute {
				s.devices[i].LastSeen = now
				_ = s.save()
			}
			return s.devices[i], nil
		}
	}
	return Device{}, ErrUnauthorized
}

// ---------------------------------------------------------------------------
// 加密会话

type cipherState struct {
	aead    cipher.AEAD
	counter uint64
}

func newCipherState(key []byte) (*cipherState, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &cipherState{aead: aead}, nil
}

func (c *cipherState) nonce() []byte {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], c.counter)
	c.counter++
	return nonce
}

func (c *cipherState) seal(plain []byte) []byte { return c.aead.Seal(nil, c.nonce(), plain, nil) }

func (c *cipherState) open(box []byte) ([]byte, error) { return c.aead.Open(nil, c.nonce(), box, nil) }

// deriveKeys 按握手内容派生两个方向的密钥；手机端（web/src/mobile/link）用同样的算法。
func deriveKeys(shared, hostPublic, clientPublic, clientNonce, hostNonce []byte) (toHost, toPhone []byte, err error) {
	transcript := sha256.Sum256(concat(hostPublic, clientPublic, clientNonce, hostNonce))
	salt := sha256.Sum256(concat([]byte(saltLabel), clientNonce, hostNonce))
	okm, err := hkdf.Key(sha256.New, shared, salt[:], string(concat([]byte(infoLabel), transcript[:])), 64)
	if err != nil {
		return nil, nil, err
	}
	return okm[:32], okm[32:], nil
}

func concat(parts ...[]byte) []byte {
	var out []byte
	for _, part := range parts {
		out = append(out, part...)
	}
	return out
}

func decode32(value string) []byte {
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(raw) != 32 {
		return nil
	}
	return raw
}

type closeCoder interface{ CloseWith(code int, reason string) }

// Serve 在一条连接上完成握手和认证，然后按 handler 处理手机的请求，直到连接断开、ctx 结束或这台手机被移除。
// hostName 是告诉手机的电脑名字。
func (s *Store) Serve(ctx context.Context, conn hostlink.MessageConn, handler http.Handler, hostName string) error {
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline := time.AfterFunc(handshakeTimeout, cancel)
	defer deadline.Stop()

	kind, data, err := conn.ReadMessage()
	if err != nil {
		return err
	}
	var hello struct {
		Type  string `json:"type"`
		V     int    `json:"v"`
		Key   string `json:"key"`
		Nonce string `json:"nonce"`
	}
	clientPublic, clientNonce := []byte(nil), []byte(nil)
	if kind == hostlink.TextMessage && json.Unmarshal(data, &hello) == nil && hello.Type == "hello" && hello.V == 1 {
		clientPublic, clientNonce = decode32(hello.Key), decode32(hello.Nonce)
	}
	if clientPublic == nil || clientNonce == nil {
		return errors.New("invalid hello")
	}
	peer, err := ecdh.X25519().NewPublicKey(clientPublic)
	if err != nil {
		return err
	}
	shared, err := s.private.ECDH(peer)
	if err != nil {
		return err
	}
	hostNonce := make([]byte, 32)
	_, _ = rand.Read(hostNonce)
	toHostKey, toPhoneKey, err := deriveKeys(shared, s.private.PublicKey().Bytes(), clientPublic, clientNonce, hostNonce)
	if err != nil {
		return err
	}
	incoming, err := newCipherState(toHostKey)
	if err != nil {
		return err
	}
	outgoing, err := newCipherState(toPhoneKey)
	if err != nil {
		return err
	}
	ready, _ := json.Marshal(map[string]any{"type": "ready", "v": 1, "nonce": base64.StdEncoding.EncodeToString(hostNonce)})
	if err = conn.WriteMessage(hostlink.TextMessage, ready); err != nil {
		return err
	}
	var sendMu sync.Mutex
	send := func(plain []byte) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		return conn.WriteMessage(hostlink.BinaryMessage, outgoing.seal(plain))
	}
	receive := func() ([]byte, error) {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		if kind != hostlink.BinaryMessage {
			return nil, errors.New("unexpected plaintext message")
		}
		return incoming.open(data)
	}
	reply := func(value any) error {
		data, _ := json.Marshal(value)
		return send(data)
	}

	first, err := receive()
	if err != nil {
		return err
	}
	var request struct {
		Type   string `json:"type"`
		Token  string `json:"token"`
		Code   string `json:"code"`
		Device struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Platform string `json:"platform"`
		} `json:"device"`
	}
	_ = json.Unmarshal(first, &request)
	var device Device
	switch request.Type {
	case "pair":
		var token string
		if device, token, err = s.pair(request.Code, request.Device.ID, request.Device.Name, request.Device.Platform); err == nil {
			err = reply(map[string]any{"type": "paired", "token": token, "device_id": device.ID, "host": map[string]string{"name": hostName}})
		}
	case "auth":
		if device, err = s.authenticate(request.Token); err == nil {
			err = reply(map[string]any{"type": "ok", "device_id": device.ID, "host": map[string]string{"name": hostName}})
		}
	default:
		err = ErrUnauthorized
	}
	if err != nil {
		code := "error"
		if errors.Is(err, ErrUnauthorized) {
			code = "unauthorized"
		}
		_ = reply(map[string]any{"type": "error", "code": code, "message": err.Error()})
		if closer, ok := conn.(closeCoder); ok && code == "unauthorized" {
			closer.CloseWith(CloseUnauthorized, "unauthorized")
		}
		return err
	}
	deadline.Stop()

	// 登记这条连接：移除这台手机时把它断开。
	handle := &cancel
	s.mu.Lock()
	if s.live[device.ID] == nil {
		s.live[device.ID] = map[*context.CancelFunc]struct{}{}
	}
	s.live[device.ID][handle] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.live[device.ID], handle)
		if len(s.live[device.ID]) == 0 {
			delete(s.live, device.ID)
		}
		s.mu.Unlock()
	}()

	// 加密通道里跑 hostlink 的帧：解密后的字节喂给 hostlink.Serve，它写出的字节加密后发回手机。
	local, remote := net.Pipe()
	defer local.Close()
	go func() {
		defer remote.Close()
		for {
			plain, err := receive()
			if err != nil {
				return
			}
			if _, err = remote.Write(plain); err != nil {
				return
			}
		}
	}()
	go func() {
		defer cancel()
		buffer := make([]byte, 64<<10)
		for {
			n, err := remote.Read(buffer)
			if n > 0 {
				if send(buffer[:n]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	// 每个请求标上是哪台手机发的（先去掉手机自己带的同名头）。
	tagged := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set(DeviceHeader, device.ID)
		handler.ServeHTTP(w, r)
	})
	return hostlink.Serve(ctx, local, nil, tagged, nil)
}
