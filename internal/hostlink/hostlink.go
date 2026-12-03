// Package hostlink 是「手机访问」用的那条长连接：用户电脑上的 Milo 主动连到 Milo Cloud，
// Milo Cloud 把手机网页发来的接口请求沿这条连接转给电脑，再把电脑的回答转回去。
//
// 电脑不开任何入站端口。连接升级后双方交换带流编号的帧，一条连接上可以同时进行多个请求
// （其中任务变化推送是一直不结束的流）。Milo Cloud 只转发，不解析也不保存请求和回答的内容。
//
// 这个文件在客户端和服务端各有一份，内容相同，修改时两边同步。
package hostlink

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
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

const (
	// Protocol 是连接升级时使用的协议名。
	Protocol = "milo-host/1"
	// ConnectPath 是电脑连到 Milo Cloud 的入口。
	ConnectPath = "/api/mobile/host"
	// HostIDHeader、HostNameHeader 是电脑连上来时报的设备编号和名字（名字是 base64url 编码的 UTF-8）。
	HostIDHeader   = "X-Milo-Host-Id"
	HostNameHeader = "X-Milo-Host-Name"

	frameRequest  = 1 // Milo Cloud → 电脑：一个请求的方法、路径和头
	frameData     = 2 // 双向：请求体或回答体的一段
	frameEnd      = 3 // 双向：这一方向的内容发完了
	frameResponse = 4 // 电脑 → Milo Cloud：回答的状态码和头
	frameReset    = 5 // 双向：放弃这个流
	framePing     = 6
	framePong     = 7
	frameNotice   = 8 // Milo Cloud → 电脑：断开前的说明（例如订阅到期）

	maxFrame = 64 << 10
	// dataChunk 是每个数据帧最多带的字节数。
	dataChunk = 32 << 10
	// streamBacklog 是单个流里还没被读走的数据帧上限：手机网络慢时只放弃这一个流，不拖住同一条连接上的其他请求。
	streamBacklog = 256
	// maxStreams 是一条连接上同时进行的请求上限。
	maxStreams = 64

	pingInterval = 25 * time.Second
	// idleTimeout 内没有收到任何帧就认为连接已经断了。
	idleTimeout  = 70 * time.Second
	writeTimeout = 30 * time.Second
)

// ErrBusy 表示这条连接上同时进行的请求太多。
var ErrBusy = errors.New("这台电脑同时处理的手机请求太多，请稍后重试")

// ErrClosed 表示连接已经断开。
var ErrClosed = errors.New("和电脑的连接已断开")

// Notice 是 Milo Cloud 断开连接前给电脑的说明；Code 让电脑显示对应的状态（例如 subscription_required）。
type Notice struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type requestHead struct {
	Method string      `json:"method"`
	Path   string      `json:"path"`
	Header http.Header `json:"header,omitempty"`
	// Body 为 true 时后面跟着请求体的数据帧，以 frameEnd 结束。
	Body bool `json:"body,omitempty"`
}

type responseHead struct {
	Status int         `json:"status"`
	Header http.Header `json:"header,omitempty"`
}

// wire 负责在连接上读写帧；写入由锁串行化，带超时，写不出去就关掉连接。
type wire struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
	once   sync.Once
	done   chan struct{}
}

func newWire(conn net.Conn, reader *bufio.Reader) *wire {
	if reader == nil {
		reader = bufio.NewReader(conn)
	}
	return &wire{conn: conn, reader: reader, done: make(chan struct{})}
}

func (w *wire) close() {
	w.once.Do(func() {
		close(w.done)
		_ = w.conn.Close()
	})
}

func (w *wire) write(kind byte, stream uint32, payload []byte) error {
	if len(payload) > maxFrame {
		return fmt.Errorf("frame too large: %d", len(payload))
	}
	var head [9]byte
	head[0] = kind
	binary.BigEndian.PutUint32(head[1:5], stream)
	binary.BigEndian.PutUint32(head[5:9], uint32(len(payload)))
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err := w.conn.Write(head[:])
	if err == nil && len(payload) > 0 {
		_, err = w.conn.Write(payload)
	}
	if err != nil {
		w.close()
	}
	return err
}

func (w *wire) writeJSON(kind byte, stream uint32, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return w.write(kind, stream, data)
}

func (w *wire) read() (kind byte, stream uint32, payload []byte, err error) {
	_ = w.conn.SetReadDeadline(time.Now().Add(idleTimeout))
	var head [9]byte
	if _, err = io.ReadFull(w.reader, head[:]); err != nil {
		return 0, 0, nil, err
	}
	size := binary.BigEndian.Uint32(head[5:9])
	if size > maxFrame {
		return 0, 0, nil, fmt.Errorf("frame too large: %d", size)
	}
	payload = make([]byte, size)
	if _, err = io.ReadFull(w.reader, payload); err != nil {
		return 0, 0, nil, err
	}
	return head[0], binary.BigEndian.Uint32(head[1:5]), payload, nil
}

// writeBody 把 body 切成数据帧发出去，最后发 frameEnd。
func (w *wire) writeBody(stream uint32, body io.Reader) error {
	buffer := make([]byte, dataChunk)
	for {
		n, err := body.Read(buffer)
		if n > 0 {
			if writeErr := w.write(frameData, stream, buffer[:n]); writeErr != nil {
				return writeErr
			}
		}
		if err == io.EOF {
			return w.write(frameEnd, stream, nil)
		}
		if err != nil {
			return err
		}
	}
}

// inbox 是一个流里等着被读走的数据：有上限，读端关闭后丢弃后续数据。
type inbox struct {
	chunks chan []byte
	once   sync.Once
	closed chan struct{}
	mu     sync.Mutex
	err    error
	rest   []byte
}

func newInbox() *inbox {
	return &inbox{chunks: make(chan []byte, streamBacklog), closed: make(chan struct{})}
}

// push 放进一段数据；积压满了返回 false。
func (b *inbox) push(data []byte) bool {
	select {
	case <-b.closed:
		return true
	default:
	}
	select {
	case b.chunks <- data:
		return true
	default:
		return false
	}
}

// finish 结束这个流：err 为 nil 表示正常读完。
func (b *inbox) finish(err error) {
	b.once.Do(func() {
		b.mu.Lock()
		b.err = err
		b.mu.Unlock()
		close(b.closed)
	})
}

func (b *inbox) Read(p []byte) (int, error) {
	if len(b.rest) == 0 {
		select {
		case chunk := <-b.chunks:
			b.rest = chunk
		default:
			select {
			case chunk := <-b.chunks:
				b.rest = chunk
			case <-b.closed:
				// 结束前已经放进来的数据仍要读完。
				select {
				case chunk := <-b.chunks:
					b.rest = chunk
				default:
					b.mu.Lock()
					err := b.err
					b.mu.Unlock()
					if err == nil {
						err = io.EOF
					}
					return 0, err
				}
			}
		}
	}
	n := copy(p, b.rest)
	b.rest = b.rest[n:]
	return n, nil
}

// ---------------------------------------------------------------------------
// Milo Cloud 这一端：把请求发给电脑。

// Session 是一台电脑连上来的连接。
type Session struct {
	wire *wire

	mu      sync.Mutex
	next    uint32
	streams map[uint32]*cloudStream
}

type cloudStream struct {
	head chan responseHead
	body *inbox
}

// Response 是电脑对一个请求的回答；Body 用完要关闭，提前关闭会让电脑停止处理这个请求。
type Response struct {
	Status int
	Header http.Header
	Body   io.ReadCloser
}

// NewSession 包装一条已经升级的连接；之后要调用 Run 读取电脑发来的帧。
func NewSession(conn net.Conn, reader *bufio.Reader) *Session {
	return &Session{wire: newWire(conn, reader), streams: map[uint32]*cloudStream{}}
}

// Done 在连接断开后关闭。
func (s *Session) Done() <-chan struct{} { return s.wire.done }

// Close 断开连接，进行中的请求都以 ErrClosed 结束。
func (s *Session) Close() { s.wire.close() }

// Notify 在断开前告诉电脑原因。
func (s *Session) Notify(notice Notice) { _ = s.wire.writeJSON(frameNotice, 0, notice) }

// Active 是这条连接上进行中的请求数。
func (s *Session) Active() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.streams)
}

// Run 读取电脑发来的帧，直到连接断开；同时定时发心跳。
func (s *Session) Run() error {
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-s.wire.done:
				return
			case <-ticker.C:
				if s.wire.write(framePing, 0, nil) != nil {
					return
				}
			}
		}
	}()
	defer func() {
		s.wire.close()
		s.mu.Lock()
		streams := s.streams
		s.streams = map[uint32]*cloudStream{}
		s.mu.Unlock()
		for _, stream := range streams {
			stream.body.finish(ErrClosed)
		}
	}()
	for {
		kind, id, payload, err := s.wire.read()
		if err != nil {
			return err
		}
		switch kind {
		case framePing:
			_ = s.wire.write(framePong, 0, nil)
		case framePong:
		case frameResponse:
			var head responseHead
			if json.Unmarshal(payload, &head) != nil {
				return errors.New("invalid response frame")
			}
			if stream := s.stream(id); stream != nil {
				select {
				case stream.head <- head:
				default:
				}
			}
		case frameData:
			if stream := s.stream(id); stream != nil && !stream.body.push(payload) {
				// 手机读得太慢：只放弃这一个流，手机页会自己重连并整体刷新。
				s.drop(id)
				stream.body.finish(errors.New("手机网络太慢，这次请求已中断"))
				_ = s.wire.write(frameReset, id, nil)
			}
		case frameEnd:
			if stream := s.drop(id); stream != nil {
				stream.body.finish(nil)
			}
		case frameReset:
			if stream := s.drop(id); stream != nil {
				stream.body.finish(ErrClosed)
			}
		}
	}
}

func (s *Session) stream(id uint32) *cloudStream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.streams[id]
}

func (s *Session) drop(id uint32) *cloudStream {
	s.mu.Lock()
	defer s.mu.Unlock()
	stream := s.streams[id]
	delete(s.streams, id)
	return stream
}

// Do 把一个请求发给电脑，等到回答的状态码和头就返回；回答体从 Response.Body 里边到边读。
func (s *Session) Do(ctx context.Context, method, path string, header http.Header, body io.Reader) (*Response, error) {
	select {
	case <-s.wire.done:
		return nil, ErrClosed
	default:
	}
	stream := &cloudStream{head: make(chan responseHead, 1), body: newInbox()}
	s.mu.Lock()
	if len(s.streams) >= maxStreams {
		s.mu.Unlock()
		return nil, ErrBusy
	}
	s.next++
	if s.next == 0 {
		s.next = 1
	}
	id := s.next
	s.streams[id] = stream
	s.mu.Unlock()
	abort := func() {
		if s.drop(id) != nil {
			_ = s.wire.write(frameReset, id, nil)
		}
		stream.body.finish(ErrClosed)
	}
	if err := s.wire.writeJSON(frameRequest, id, requestHead{Method: method, Path: path, Header: header, Body: body != nil}); err != nil {
		abort()
		return nil, ErrClosed
	}
	if body != nil {
		if err := s.wire.writeBody(id, body); err != nil {
			abort()
			return nil, err
		}
	}
	select {
	case head := <-stream.head:
		return &Response{Status: head.Status, Header: head.Header, Body: &responseBody{inbox: stream.body, abort: abort}}, nil
	case <-stream.body.closed:
		// 回答很短时「头到了」和「结束了」会同时就绪：头总是先处理的，先看一眼，别把一个完整的回答当成断线。
		select {
		case head := <-stream.head:
			return &Response{Status: head.Status, Header: head.Header, Body: &responseBody{inbox: stream.body, abort: abort}}, nil
		default:
		}
		abort()
		return nil, ErrClosed
	case <-ctx.Done():
		abort()
		return nil, ctx.Err()
	case <-s.wire.done:
		abort()
		return nil, ErrClosed
	}
}

// Stream 是和电脑之间的一条双向流：Milo Cloud 边往里写（手机发来的内容）边从里读（电脑的回答），互不等待。
// 手机 App 经 Milo Cloud 中转的加密通道走这种流，Milo Cloud 只搬运字节。
type Stream struct {
	Status int
	Header http.Header

	wire    *wire
	id      uint32
	body    *inbox
	abort   func()
	endOnce sync.Once
}

func (st *Stream) Read(p []byte) (int, error) { return st.body.Read(p) }

func (st *Stream) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		n := min(len(p), dataChunk)
		if err := st.wire.write(frameData, st.id, p[:n]); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

// CloseWrite 表示这一方向发完了；电脑那边读到结尾。
func (st *Stream) CloseWrite() {
	st.endOnce.Do(func() { _ = st.wire.write(frameEnd, st.id, nil) })
}

// Close 放弃这条流，电脑上对应的处理随即停下。
func (st *Stream) Close() error {
	st.abort()
	return nil
}

// Open 向电脑打开一条双向流，等到电脑回了状态码就返回。
func (s *Session) Open(ctx context.Context, path string, header http.Header) (*Stream, error) {
	select {
	case <-s.wire.done:
		return nil, ErrClosed
	default:
	}
	stream := &cloudStream{head: make(chan responseHead, 1), body: newInbox()}
	s.mu.Lock()
	if len(s.streams) >= maxStreams {
		s.mu.Unlock()
		return nil, ErrBusy
	}
	s.next++
	if s.next == 0 {
		s.next = 1
	}
	id := s.next
	s.streams[id] = stream
	s.mu.Unlock()
	abort := func() {
		if s.drop(id) != nil {
			_ = s.wire.write(frameReset, id, nil)
		}
		stream.body.finish(ErrClosed)
	}
	if err := s.wire.writeJSON(frameRequest, id, requestHead{Method: http.MethodPost, Path: path, Header: header, Body: true}); err != nil {
		abort()
		return nil, ErrClosed
	}
	select {
	case head := <-stream.head:
		return &Stream{Status: head.Status, Header: head.Header, wire: s.wire, id: id, body: stream.body, abort: abort}, nil
	case <-stream.body.closed:
		select {
		case head := <-stream.head:
			return &Stream{Status: head.Status, Header: head.Header, wire: s.wire, id: id, body: stream.body, abort: abort}, nil
		default:
		}
		abort()
		return nil, ErrClosed
	case <-ctx.Done():
		abort()
		return nil, ctx.Err()
	case <-s.wire.done:
		abort()
		return nil, ErrClosed
	}
}

type responseBody struct {
	*inbox
	abort func()
}

func (b *responseBody) Close() error {
	b.abort()
	return nil
}

// Accept 在 Milo Cloud 上把电脑的请求升级成长连接。
func Accept(w http.ResponseWriter, r *http.Request) (net.Conn, *bufio.Reader, error) {
	if r.Header.Get("Upgrade") != Protocol {
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		return nil, nil, errors.New("upgrade required")
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "connection upgrade unsupported", http.StatusInternalServerError)
		return nil, nil, errors.New("hijack unsupported")
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	if _, err = buffered.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + Protocol + "\r\nConnection: Upgrade\r\n\r\n"); err == nil {
		err = buffered.Flush()
	}
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, buffered.Reader, nil
}

// ---------------------------------------------------------------------------
// 电脑这一端：连到 Milo Cloud，处理转来的请求。

// RejectError 是 Milo Cloud 拒绝电脑连接时的回答（没登录、没订阅等）。
type RejectError struct {
	Status  int
	Code    string
	Message string
}

func (e *RejectError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("Milo Cloud 拒绝了连接（%d）", e.Status)
}

// Dial 从电脑连到 Milo Cloud 并升级连接。
func Dial(ctx context.Context, base string, header http.Header) (net.Conn, *bufio.Reader, error) {
	target, err := url.Parse(strings.TrimSuffix(base, "/") + ConnectPath)
	if err != nil || target.Host == "" || target.Scheme != "http" && target.Scheme != "https" {
		return nil, nil, fmt.Errorf("invalid service URL %q", base)
	}
	host := target.Host
	if target.Port() == "" {
		port := "80"
		if target.Scheme == "https" {
			port = "443"
		}
		host = net.JoinHostPort(target.Hostname(), port)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var conn net.Conn
	if target.Scheme == "https" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: target.Hostname()}}).DialContext(ctx, "tcp", host)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", host)
	}
	if err != nil {
		return nil, nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	for key, values := range header {
		request.Header[key] = values
	}
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", Protocol)
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if err = request.Write(conn); err != nil {
		conn.Close()
		return nil, nil, err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		response.Body.Close()
		conn.Close()
		reject := &RejectError{Status: response.StatusCode}
		var value struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if json.Unmarshal(body, &value) == nil {
			reject.Code, reject.Message = value.Code, value.Error
		}
		return nil, nil, reject
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, reader, nil
}

type hostStream struct {
	cancel context.CancelFunc
	body   *inbox
}

// Serve 在电脑上处理 Milo Cloud 转来的请求，直到连接断开或 ctx 结束。handler 只应包含允许手机访问的接口。
// onNotice 收到 Milo Cloud 断开前的说明；可以为空。
func Serve(ctx context.Context, conn net.Conn, reader *bufio.Reader, handler http.Handler, onNotice func(Notice)) error {
	w := newWire(conn, reader)
	defer w.close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		w.close()
	}()
	var mu sync.Mutex
	streams := map[uint32]*hostStream{}
	drop := func(id uint32) *hostStream {
		mu.Lock()
		defer mu.Unlock()
		stream := streams[id]
		delete(streams, id)
		return stream
	}
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		for _, stream := range streams {
			stream.cancel()
			stream.body.finish(ErrClosed)
		}
	}()
	for {
		kind, id, payload, err := w.read()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		switch kind {
		case framePing:
			_ = w.write(framePong, 0, nil)
		case framePong:
		case frameNotice:
			var notice Notice
			if json.Unmarshal(payload, &notice) == nil && onNotice != nil {
				onNotice(notice)
			}
		case frameRequest:
			var head requestHead
			if json.Unmarshal(payload, &head) != nil {
				return errors.New("invalid request frame")
			}
			requestCtx, cancelRequest := context.WithCancel(ctx)
			stream := &hostStream{cancel: cancelRequest, body: newInbox()}
			if !head.Body {
				stream.body.finish(nil)
			}
			mu.Lock()
			busy := len(streams) >= maxStreams
			if !busy {
				streams[id] = stream
			}
			mu.Unlock()
			if busy {
				cancelRequest()
				_ = w.writeJSON(frameResponse, id, responseHead{Status: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": {"application/json"}}})
				_ = w.write(frameData, id, []byte(`{"error":"`+ErrBusy.Error()+`"}`))
				_ = w.write(frameEnd, id, nil)
				continue
			}
			go func() {
				defer cancelRequest()
				serveRequest(requestCtx, w, id, head, stream.body, handler)
				if drop(id) != nil {
					_ = w.write(frameEnd, id, nil)
				}
			}()
		case frameData:
			mu.Lock()
			stream := streams[id]
			mu.Unlock()
			if stream != nil && !stream.body.push(payload) {
				stream.body.finish(errors.New("request body backlog exceeded"))
			}
		case frameEnd:
			mu.Lock()
			stream := streams[id]
			mu.Unlock()
			if stream != nil {
				stream.body.finish(nil)
			}
		case frameReset:
			if stream := drop(id); stream != nil {
				stream.cancel()
				stream.body.finish(ErrClosed)
			}
		}
	}
}

func serveRequest(ctx context.Context, w *wire, id uint32, head requestHead, body io.Reader, handler http.Handler) {
	writer := &hostWriter{wire: w, id: id, header: http.Header{}}
	defer func() {
		if recover() != nil && !writer.wrote {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusInternalServerError)
			_, _ = writer.Write([]byte(`{"error":"internal error"}`))
		}
		writer.WriteHeader(http.StatusOK)
	}()
	target, err := url.ParseRequestURI(head.Path)
	if err != nil || target.Host != "" || target.Scheme != "" || !strings.HasPrefix(target.Path, "/") {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte(`{"error":"invalid path"}`))
		return
	}
	request, err := http.NewRequestWithContext(ctx, head.Method, target.String(), body)
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	request.RequestURI = target.RequestURI()
	if head.Body {
		request.ContentLength = -1
	}
	for key, values := range head.Header {
		request.Header[http.CanonicalHeaderKey(key)] = values
	}
	// 不是本机来的请求：对端地址写成明显的非回环值，本机同源校验不会把它当成本机。
	request.RemoteAddr = "192.0.2.1:0"
	request.Host = "mobile.milo.invalid"
	handler.ServeHTTP(writer, request)
}

// hostWriter 把处理结果写成帧；实现 http.Flusher，推送类接口每次写入都立即发出。
type hostWriter struct {
	wire   *wire
	id     uint32
	header http.Header
	wrote  bool
	failed bool
}

func (w *hostWriter) Header() http.Header { return w.header }

func (w *hostWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	if w.wire.writeJSON(frameResponse, w.id, responseHead{Status: status, Header: w.header.Clone()}) != nil {
		w.failed = true
	}
}

func (w *hostWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.failed {
		return 0, ErrClosed
	}
	written := 0
	for len(p) > 0 {
		n := min(len(p), dataChunk)
		if err := w.wire.write(frameData, w.id, p[:n]); err != nil {
			w.failed = true
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (w *hostWriter) Flush() { w.WriteHeader(http.StatusOK) }
