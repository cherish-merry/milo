package hostlink

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// 手机 App 和电脑（同网直连）、和 Milo Cloud（中转）之间用 WebSocket。这里是够用的最小实现（RFC 6455）：
// 文本和二进制消息、分片重组、ping/pong、关闭；不支持扩展和压缩。消息有大小上限。
//
// 这个文件在客户端和服务端各有一份，内容相同，修改时两边同步。

const (
	// TextMessage、BinaryMessage 是消息类型，取值就是 WebSocket 的操作码。
	TextMessage   = 1
	BinaryMessage = 2

	wsContinuation = 0
	wsClose        = 8
	wsPing         = 9
	wsPong         = 10

	// MaxMessage 是一条消息的上限。
	MaxMessage = 1 << 20

	wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

// MessageConn 是按消息收发的连接：WebSocket，或者经 Milo Cloud 转过来的流（见 FramedConn）。
type MessageConn interface {
	// ReadMessage 读下一条消息；连接关闭时返回错误。
	ReadMessage() (kind int, data []byte, err error)
	WriteMessage(kind int, data []byte) error
	Close() error
}

// WSConn 是一条 WebSocket 连接。读只能由一个协程进行；写可以并发。
type WSConn struct {
	conn   net.Conn
	reader *bufio.Reader
	// client 为真时发出的帧要加掩码（客户端一侧，测试和工具用）。
	client bool
	mu     sync.Mutex
	once   sync.Once
	// closeCode 是对端关闭时给的状态码，没给时为 0。
	closeCode int
}

// CloseCode 是对端关闭连接时给的状态码（读到结束之后才有意义）。
func (c *WSConn) CloseCode() int { return c.closeCode }

// AcceptWS 把一个 HTTP 请求升级成 WebSocket。
func AcceptWS(w http.ResponseWriter, r *http.Request) (*WSConn, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || key == "" || r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "websocket upgrade required", http.StatusUpgradeRequired)
		return nil, errors.New("websocket upgrade required")
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "connection upgrade unsupported", http.StatusInternalServerError)
		return nil, errors.New("hijack unsupported")
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	sum := sha1.Sum([]byte(key + wsGUID))
	if _, err = buffered.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + base64.StdEncoding.EncodeToString(sum[:]) + "\r\n\r\n"); err == nil {
		err = buffered.Flush()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &WSConn{conn: conn, reader: buffered.Reader}, nil
}

// DialWS 作为客户端连到一个 ws:// 地址（测试和本机工具用；不支持 wss）。
func DialWS(target string, header http.Header) (*WSConn, error) {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "ws" || u.Host == "" {
		return nil, fmt.Errorf("invalid websocket URL %q", target)
	}
	conn, err := net.DialTimeout("tcp", u.Host, 10*time.Second)
	if err != nil {
		return nil, err
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	key := base64.StdEncoding.EncodeToString(raw)
	request, _ := http.NewRequest(http.MethodGet, "http://"+u.Host+u.RequestURI(), nil)
	for name, values := range header {
		request.Header[name] = values
	}
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Version", "13")
	request.Header.Set("Sec-WebSocket-Key", key)
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if err = request.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		response.Body.Close()
		conn.Close()
		return nil, fmt.Errorf("websocket refused: %d %s", response.StatusCode, strings.TrimSpace(string(body)))
	}
	_ = conn.SetDeadline(time.Time{})
	return &WSConn{conn: conn, reader: reader, client: true}, nil
}

// RemoteAddr 是对端地址。
func (c *WSConn) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }

func (c *WSConn) Close() error {
	c.once.Do(func() {
		_ = c.writeFrame(wsClose, nil)
		_ = c.conn.Close()
	})
	return nil
}

// CloseWith 带状态码和原因关闭（手机据此区分「凭据失效」和普通断线）。
func (c *WSConn) CloseWith(code int, reason string) {
	c.once.Do(func() {
		payload := make([]byte, 2, 2+len(reason))
		binary.BigEndian.PutUint16(payload, uint16(code))
		_ = c.writeFrame(wsClose, append(payload, reason...))
		_ = c.conn.Close()
	})
}

func (c *WSConn) WriteMessage(kind int, data []byte) error {
	if len(data) > MaxMessage {
		return errors.New("websocket message too large")
	}
	return c.writeFrame(byte(kind), data)
}

func (c *WSConn) writeFrame(opcode byte, data []byte) error {
	head := make([]byte, 0, 14)
	head = append(head, 0x80|opcode)
	mask := byte(0)
	if c.client {
		mask = 0x80
	}
	switch {
	case len(data) < 126:
		head = append(head, mask|byte(len(data)))
	case len(data) <= 0xffff:
		head = append(head, mask|126, byte(len(data)>>8), byte(len(data)))
	default:
		head = append(head, mask|127)
		head = binary.BigEndian.AppendUint64(head, uint64(len(data)))
	}
	if c.client {
		key := make([]byte, 4)
		_, _ = rand.Read(key)
		head = append(head, key...)
		masked := make([]byte, len(data))
		for i := range data {
			masked[i] = data[i] ^ key[i%4]
		}
		data = masked
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := c.conn.Write(head); err != nil {
		return err
	}
	if len(data) > 0 {
		if _, err := c.conn.Write(data); err != nil {
			return err
		}
	}
	return nil
}

// ReadMessage 读下一条完整消息；ping 自动回 pong，超过 idleTimeout 没有任何帧就认为断了。
func (c *WSConn) ReadMessage() (int, []byte, error) {
	var message []byte
	kind := 0
	for {
		_ = c.conn.SetReadDeadline(time.Now().Add(idleTimeout))
		var head [2]byte
		if _, err := io.ReadFull(c.reader, head[:]); err != nil {
			return 0, nil, err
		}
		fin, opcode, masked := head[0]&0x80 != 0, head[0]&0x0f, head[1]&0x80 != 0
		if head[0]&0x70 != 0 {
			return 0, nil, errors.New("websocket extensions are not supported")
		}
		size := uint64(head[1] & 0x7f)
		switch size {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
				return 0, nil, err
			}
			size = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(c.reader, ext[:]); err != nil {
				return 0, nil, err
			}
			size = binary.BigEndian.Uint64(ext[:])
		}
		// 服务端只接受带掩码的帧，客户端只接受不带掩码的帧。
		if masked == c.client {
			return 0, nil, errors.New("websocket frame masking mismatch")
		}
		if size > MaxMessage || uint64(len(message))+size > MaxMessage || opcode >= wsClose && size > 125 {
			return 0, nil, errors.New("websocket message too large")
		}
		var key [4]byte
		if masked {
			if _, err := io.ReadFull(c.reader, key[:]); err != nil {
				return 0, nil, err
			}
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(c.reader, payload); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= key[i%4]
			}
		}
		switch opcode {
		case wsPing:
			_ = c.writeFrame(wsPong, payload)
		case wsPong:
		case wsClose:
			if len(payload) >= 2 {
				c.closeCode = int(binary.BigEndian.Uint16(payload))
			}
			return 0, nil, io.EOF
		case TextMessage, BinaryMessage:
			if kind != 0 {
				return 0, nil, errors.New("websocket message interleaved")
			}
			kind, message = int(opcode), payload
			if fin {
				return kind, message, nil
			}
		case wsContinuation:
			if kind == 0 {
				return 0, nil, errors.New("websocket continuation without a start")
			}
			message = append(message, payload...)
			if fin {
				return kind, message, nil
			}
		default:
			return 0, nil, errors.New("websocket opcode not supported")
		}
	}
}

// FramedConn 把一对字节流包成按消息收发的连接：每条消息是 1 字节类型 + 4 字节长度 + 内容。
// Milo Cloud 把手机的 WebSocket 消息这样写进给电脑的流里，电脑再原样读出来。
type FramedConn struct {
	reader io.Reader
	writer io.Writer
	closer func()
	mu     sync.Mutex
	once   sync.Once
}

// NewFramedConn 用读端、写端和关闭动作组成连接；flush 在每条消息写完后调用，可以为空。
func NewFramedConn(reader io.Reader, writer io.Writer, closer func()) *FramedConn {
	return &FramedConn{reader: reader, writer: writer, closer: closer}
}

func (c *FramedConn) ReadMessage() (int, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(c.reader, head[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[1:])
	if size > MaxMessage || head[0] != TextMessage && head[0] != BinaryMessage {
		return 0, nil, errors.New("invalid framed message")
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(c.reader, data); err != nil {
		return 0, nil, err
	}
	return int(head[0]), data, nil
}

func (c *FramedConn) WriteMessage(kind int, data []byte) error {
	if len(data) > MaxMessage {
		return errors.New("framed message too large")
	}
	buffer := make([]byte, 5, 5+len(data))
	buffer[0] = byte(kind)
	binary.BigEndian.PutUint32(buffer[1:], uint32(len(data)))
	buffer = append(buffer, data...)
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.writer.Write(buffer); err != nil {
		return err
	}
	if flusher, ok := c.writer.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}

func (c *FramedConn) Close() error {
	c.once.Do(func() {
		if c.closer != nil {
			c.closer()
		}
	})
	return nil
}
