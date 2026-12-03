package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/hostlink"
	"github.com/milo-dev/milo/internal/task"
)

// appClient 是测试里的手机 App：只用配对二维码里的信息，按 internal/mobilelink 的协议握手，
// 之后在加密通道上发请求。算法在这里独立写了一遍，和实现对不上测试就会失败。
type appClient struct {
	reply   map[string]any
	session *hostlink.Session
}

type gcmCounter struct {
	aead cipher.AEAD
	n    uint64
}

func newGCM(key []byte) *gcmCounter {
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	return &gcmCounter{aead: aead}
}
func (g *gcmCounter) nonce() []byte {
	nonce := make([]byte, 12)
	binary.BigEndian.PutUint64(nonce[4:], g.n)
	g.n++
	return nonce
}

func appConnect(conn hostlink.MessageConn, hostKey string, first map[string]any) (*appClient, error) {
	hostPublic, _ := base64.StdEncoding.DecodeString(hostKey)
	private, _ := ecdh.X25519().GenerateKey(rand.Reader)
	clientPublic := private.PublicKey().Bytes()
	clientNonce := make([]byte, 32)
	_, _ = rand.Read(clientNonce)
	hello, _ := json.Marshal(map[string]any{"type": "hello", "v": 1, "key": base64.StdEncoding.EncodeToString(clientPublic), "nonce": base64.StdEncoding.EncodeToString(clientNonce)})
	if err := conn.WriteMessage(hostlink.TextMessage, hello); err != nil {
		return nil, err
	}
	_, data, err := conn.ReadMessage()
	if err != nil {
		return nil, err
	}
	var ready struct{ Type, Nonce string }
	_ = json.Unmarshal(data, &ready)
	hostNonce, _ := base64.StdEncoding.DecodeString(ready.Nonce)
	peer, err := ecdh.X25519().NewPublicKey(hostPublic)
	if err != nil {
		return nil, err
	}
	shared, _ := private.ECDH(peer)
	join := func(parts ...[]byte) (out []byte) {
		for _, part := range parts {
			out = append(out, part...)
		}
		return out
	}
	transcript := sha256.Sum256(join(hostPublic, clientPublic, clientNonce, hostNonce))
	salt := sha256.Sum256(join([]byte("milo-mobile/v1/salt\x00"), clientNonce, hostNonce))
	okm, err := hkdf.Key(sha256.New, shared, salt[:], string(join([]byte("milo-mobile/v1/session\x00"), transcript[:])), 64)
	if err != nil {
		return nil, err
	}
	out, in := newGCM(okm[:32]), newGCM(okm[32:])
	message, _ := json.Marshal(first)
	if err = conn.WriteMessage(hostlink.BinaryMessage, out.aead.Seal(nil, out.nonce(), message, nil)); err != nil {
		return nil, err
	}
	if _, data, err = conn.ReadMessage(); err != nil {
		return nil, err
	}
	plain, err := in.aead.Open(nil, in.nonce(), data, nil)
	if err != nil {
		return nil, err
	}
	client := &appClient{}
	_ = json.Unmarshal(plain, &client.reply)
	if client.reply["type"] == "error" {
		return client, errors.New("refused: " + client.reply["code"].(string))
	}
	local, remote := net.Pipe()
	go func() {
		defer remote.Close()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			plain, err := in.aead.Open(nil, in.nonce(), data, nil)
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
			if n > 0 && conn.WriteMessage(hostlink.BinaryMessage, out.aead.Seal(nil, out.nonce(), buffer[:n], nil)) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}()
	client.session = hostlink.NewSession(local, nil)
	go func() { _ = client.session.Run() }()
	return client, nil
}

func localCall(t *testing.T, handler http.Handler, method, path, body string) (int, string) {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:8766"
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.String()
}

func decodeOffer(t *testing.T, body string) pairingOffer {
	t.Helper()
	var answer struct{ URL string }
	_ = json.Unmarshal([]byte(body), &answer)
	code, found := strings.CutPrefix(answer.URL, "milo://pair?code=")
	raw, err := base64.RawURLEncoding.DecodeString(code)
	var offer pairingOffer
	if !found || err != nil || json.Unmarshal(raw, &offer) != nil {
		t.Fatalf("pairing link %q", answer.URL)
	}
	return offer
}

func directService(t *testing.T, cloudURL, token string) (*Service, http.Handler) {
	s := newMobileService(t, cloudURL, token)
	t.Cleanup(func() { s.mobileDirect().stop() })
	mux := http.NewServeMux()
	s.registerMobileDirect(mux)
	s.registerMobileAccess(mux)
	return s, localOnly(mux)
}

// 同网直连：不登录 Milo Cloud，打开开关后电脑出配对码，手机凭配对码直连、换到设备凭据，只能用白名单接口；
// 在电脑上移除这台手机后连接断开、凭据失效。
func TestPhoneAppPairsAndConnectsDirectlyWithoutSigningIn(t *testing.T) {
	_, local := directService(t, "", "")
	if status, body := localCall(t, local, "POST", "/api/settings/mobile/direct/pair", ""); status != http.StatusConflict {
		t.Fatalf("pairing while everything is off: %d %s", status, body)
	}
	status, body := localCall(t, local, "PUT", "/api/settings/mobile/direct", `{"enabled":true}`)
	var view mobileDirectView
	if _ = json.Unmarshal([]byte(body), &view); status != http.StatusOK || !view.Enabled || view.Port == 0 || view.Relay {
		t.Fatalf("enable: %d %s", status, body)
	}
	status, body = localCall(t, local, "POST", "/api/settings/mobile/direct/pair", "")
	offer := decodeOffer(t, body)
	if status != http.StatusOK || offer.V != 1 || offer.Key == "" || offer.Code == "" || offer.Relay != "" || time.Until(time.UnixMilli(offer.Expires)) < 9*time.Minute {
		t.Fatalf("offer: %d %+v", status, offer)
	}
	endpoint := "ws://127.0.0.1:" + view.portString() + mobileLinkPath
	dial := func() hostlink.MessageConn {
		conn, err := hostlink.DialWS(endpoint, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	app, err := appConnect(dial(), offer.Key, map[string]any{"type": "pair", "code": offer.Code, "device": map[string]any{"id": "pixel-0001", "name": "Pixel 9", "platform": "android"}})
	if err != nil {
		t.Fatal(err)
	}
	token := app.reply["token"].(string)
	if status, body := phoneCall(t, app.session, "GET", "/api/tasks?view=summary", ""); status != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Fatalf("task list over the direct link: %d %s", status, body)
	}
	for _, path := range []string{"/api/settings/mobile/direct", "/api/settings/data-dir", "/api/settings/mobile", mobileLinkPath} {
		if status, _ := phoneCall(t, app.session, "GET", path, ""); status != http.StatusForbidden {
			t.Fatalf("%s over the direct link answered %d", path, status)
		}
	}
	if status, _ := phoneCall(t, app.session, "POST", "/api/settings/mobile/direct/pair", "{}"); status != http.StatusForbidden {
		t.Fatalf("a phone minted a pairing code: %d", status)
	}
	_, body = localCall(t, local, "GET", "/api/settings/mobile/direct", "")
	if _ = json.Unmarshal([]byte(body), &view); len(view.Devices) != 1 || view.Devices[0].Name != "Pixel 9" || view.Devices[0].Online != 1 || strings.Contains(body, token) || strings.Contains(body, "token_sha256\":\"") && !strings.Contains(body, `"token_sha256":""`) {
		t.Fatalf("devices: %s", body)
	}
	// 入口只有这一条路，别的路径什么都没有；没配对的连不上。
	if response, err := http.Get("http://127.0.0.1:" + view.portString() + "/api/tasks"); err != nil || response.StatusCode != http.StatusNotFound {
		t.Fatalf("plain request on the phone port: %v %v", response, err)
	}
	if _, err := appConnect(dial(), offer.Key, map[string]any{"type": "auth", "token": "mdt-wrong"}); err == nil {
		t.Fatal("an unpaired phone connected")
	}
	if status, _ := localCall(t, local, "DELETE", "/api/settings/mobile/direct/devices/pixel-0001", ""); status != http.StatusOK {
		t.Fatalf("remove answered %d", status)
	}
	select {
	case <-app.session.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the removed phone stayed connected")
	}
	if _, err := appConnect(dial(), offer.Key, map[string]any{"type": "auth", "token": token}); err == nil {
		t.Fatal("the removed phone reconnected")
	}
	// 关掉开关后端口不再监听。
	localCall(t, local, "PUT", "/api/settings/mobile/direct", `{"enabled":false}`)
	if _, err := hostlink.DialWS(endpoint, nil); err == nil {
		t.Fatal("the phone port stayed open after turning direct access off")
	}
}

func (v mobileDirectView) portString() string { return strconv.Itoa(v.Port) }

// 经 Milo Cloud 中转：云端只是把手机的消息原样转进电脑已有的连接，手机和电脑之间仍是同一层端到端加密，
// 认的还是配对时的设备凭据。
func TestPhoneAppReachesTheComputerThroughTheRelay(t *testing.T) {
	cloud := newFakeMobileCloud(t)
	s, local := directService(t, cloud.server.URL, "good")
	if _, err := s.mobileAccess().enable(true); err != nil {
		t.Fatal(err)
	}
	hostID := <-cloud.hostID
	session := <-cloud.sessions
	status, body := localCall(t, local, "POST", "/api/settings/mobile/direct/pair", "")
	offer := decodeOffer(t, body)
	wantRelay := "ws" + strings.TrimPrefix(cloud.server.URL, "http") + "/api/mobile/link/" + hostID
	if status != http.StatusOK || offer.Relay != wantRelay || len(offer.Endpoints) != 0 {
		t.Fatalf("offer with only the relay on: %d %+v want %s", status, offer, wantRelay)
	}
	// 云端这一侧：在电脑的连接上开一条双向流，把「手机」的消息装帧写进去（真实的云端见服务端仓库 mobile_link.go）。
	open := func() hostlink.MessageConn {
		stream, err := session.Open(context.Background(), mobileLinkPath, nil)
		if err != nil || stream.Status != http.StatusOK {
			t.Fatalf("open the relay stream: %v", err)
		}
		t.Cleanup(func() { stream.Close() })
		return hostlink.NewFramedConn(stream, stream, func() { stream.Close() })
	}
	app, err := appConnect(open(), offer.Key, map[string]any{"type": "pair", "code": offer.Code, "device": map[string]any{"id": "iphone-0001", "name": "iPhone"}})
	if err != nil {
		t.Fatal(err)
	}
	if status, body := phoneCall(t, app.session, "GET", "/api/mobile/defaults", ""); status != http.StatusOK || !strings.Contains(body, `"permission_mode"`) {
		t.Fatalf("request through the relay: %d %s", status, body)
	}
	stream, err := app.session.Do(context.Background(), "GET", "/api/stream", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 64)
	if n, err := io.ReadAtLeast(stream.Body, buffer, 6); err != nil || !strings.HasPrefix(string(buffer[:n]), "retry:") {
		t.Fatalf("task stream through the relay: %q %v", buffer[:n], err)
	}
	stream.Body.Close()
	// 同一个凭据换一条路（比如回到家里的局域网）也认。
	if _, err = appConnect(open(), offer.Key, map[string]any{"type": "auth", "token": app.reply["token"]}); err != nil {
		t.Fatalf("reconnect with the device token through the relay: %v", err)
	}
	// 没有凭据的人经云端也进不来。
	if _, err = appConnect(open(), offer.Key, map[string]any{"type": "auth", "token": "mdt-guess"}); err == nil {
		t.Fatal("a stranger got in through the relay")
	}
}

// 任务的产出文件（这里是一份 300KB 的二进制内容）经 App 的加密通道取回，和电脑上的逐字节一致；
// 「在电脑上用默认应用打开」这类操作手机用不了。
func TestPhoneAppDownloadsTaskOutputsOverTheEncryptedLink(t *testing.T) {
	s, local := directService(t, "", "")
	localCall(t, local, "PUT", "/api/settings/mobile/direct", `{"enabled":true}`)
	created, err := s.Store.CreateTaskInWorkspace("出一张图", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	content := make([]byte, 300<<10)
	_, _ = rand.Read(content)
	sum := sha256.Sum256(content)
	loaded, err := s.Store.LoadTask(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	loaded.Artifacts = append(loaded.Artifacts, task.TaskArtifact{ID: "art-0001", Name: "图.png", SHA256: hex.EncodeToString(sum[:]), Size: len(content), EvidenceID: "e1", CreatedAt: time.Now(), Content: content})
	if err = s.Store.SaveTask(loaded); err != nil {
		t.Fatal(err)
	}
	_, body := localCall(t, local, "POST", "/api/settings/mobile/direct/pair", "")
	offer := decodeOffer(t, body)
	var view mobileDirectView
	_, body = localCall(t, local, "GET", "/api/settings/mobile/direct", "")
	_ = json.Unmarshal([]byte(body), &view)
	conn, err := hostlink.DialWS("ws://127.0.0.1:"+view.portString()+mobileLinkPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	app, err := appConnect(conn, offer.Key, map[string]any{"type": "pair", "code": offer.Code, "device": map[string]any{"id": "pixel-0001", "name": "Pixel 9"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	response, err := app.session.Do(ctx, "GET", "/api/tasks/"+created.ID+"/artifacts/art-0001", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	got, err := io.ReadAll(response.Body)
	if err != nil || response.Status != http.StatusOK || !bytes.Equal(got, content) {
		t.Fatalf("artifact over the encrypted link: status=%d len=%d err=%v", response.Status, len(got), err)
	}
	if status, _ := phoneCall(t, app.session, "POST", "/api/tasks/"+created.ID+"/artifacts/art-0001/open", `{}`); status != http.StatusForbidden {
		t.Fatalf("the phone opened a file on the computer: %d", status)
	}
}
