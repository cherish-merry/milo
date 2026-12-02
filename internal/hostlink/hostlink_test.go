package hostlink

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// pair 起一个假的 Milo Cloud 入口，让「电脑」连上来，返回云端这一侧的会话。
func pair(t *testing.T, handler http.Handler) *Session {
	t.Helper()
	sessions := make(chan *Session, 1)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ConnectPath || r.Header.Get("Authorization") != "Bearer good" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, `{"error":"需要订阅","code":"subscription_required"}`)
			return
		}
		conn, reader, err := Accept(w, r)
		if err != nil {
			return
		}
		session := NewSession(conn, reader)
		sessions <- session
		_ = session.Run()
	}))
	t.Cleanup(cloud.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conn, reader, err := Dial(ctx, cloud.URL, http.Header{"Authorization": {"Bearer good"}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = Serve(ctx, conn, reader, handler, nil) }()
	session := <-sessions
	t.Cleanup(session.Close)
	return session
}

func TestRequestAndResponseBodiesCrossTheLink(t *testing.T) {
	session := pair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.HasPrefix(r.RemoteAddr, "127.") {
			t.Errorf("tunneled request must not look local, got %s", r.RemoteAddr)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, "%s %s?%s %s %d", r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("X-Test"), len(body))
	}))
	big := strings.Repeat("x", 200<<10)
	response, err := session.Do(context.Background(), "POST", "/api/tasks?view=summary", http.Header{"X-Test": {"yes"}}, strings.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	if response.Status != http.StatusCreated || response.Header.Get("Content-Type") != "application/json" || string(data) != fmt.Sprintf("POST /api/tasks?view=summary yes %d", len(big)) {
		t.Fatalf("status=%d header=%v body=%s", response.Status, response.Header, data)
	}
	if session.Active() != 0 {
		t.Fatalf("finished request still counted: %d", session.Active())
	}
}

func TestStreamingResponseArrivesAsWrittenAndClosingStopsTheHandler(t *testing.T) {
	stopped := make(chan struct{})
	session := pair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: ready\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(stopped)
	}))
	response, err := session.Do(context.Background(), "GET", "/api/stream", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil || line != "event: ready\n" {
		t.Fatalf("line=%q err=%v", line, err)
	}
	// 同一条连接上别的请求不受这个没结束的流影响。
	other, err := session.Do(context.Background(), "GET", "/api/stream", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	other.Body.Close()
	response.Body.Close()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("handler kept running after the phone went away")
	}
}

func TestSlowReaderOnlyLosesItsOwnStream(t *testing.T) {
	session := pair(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/flood" {
			chunk := make([]byte, dataChunk)
			for i := 0; i < streamBacklog*2 && r.Context().Err() == nil; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
			return
		}
		fmt.Fprint(w, "ok")
	}))
	flood, err := session.Do(context.Background(), "GET", "/flood", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer flood.Body.Close()
	// 不读 flood，另一个请求照常完成。
	deadline := time.Now().Add(5 * time.Second)
	for {
		response, err := session.Do(context.Background(), "GET", "/ok", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if string(data) != "ok" {
			t.Fatalf("other request broken: %q", data)
		}
		if session.Active() == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("flooded stream was never dropped")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err = io.Copy(io.Discard, flood.Body); err == nil {
		t.Fatal("dropped stream must end with an error, not a clean EOF")
	}
}

func TestRejectedDialCarriesTheReason(t *testing.T) {
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = io.WriteString(w, `{"error":"需要订阅","code":"subscription_required"}`)
	}))
	defer cloud.Close()
	_, _, err := Dial(context.Background(), cloud.URL, nil)
	reject, ok := err.(*RejectError)
	if !ok || reject.Status != http.StatusPaymentRequired || reject.Code != "subscription_required" || reject.Message != "需要订阅" {
		t.Fatalf("err=%#v", err)
	}
}

func TestNoticeReachesTheHostAndPendingRequestsFailWhenTheLinkDrops(t *testing.T) {
	notices := make(chan Notice, 1)
	sessions := make(chan *Session, 1)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, reader, err := Accept(w, r)
		if err != nil {
			return
		}
		session := NewSession(conn, reader)
		sessions <- session
		_ = session.Run()
	}))
	defer cloud.Close()
	conn, reader, err := Dial(context.Background(), cloud.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() {
		served <- Serve(context.Background(), conn, reader, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}), func(n Notice) { notices <- n })
	}()
	session := <-sessions
	failed := make(chan error, 1)
	go func() {
		_, err := session.Do(context.Background(), "GET", "/hang", nil, nil)
		failed <- err
	}()
	time.Sleep(50 * time.Millisecond)
	session.Notify(Notice{Code: "subscription_required", Message: "订阅已到期"})
	select {
	case notice := <-notices:
		if notice.Code != "subscription_required" {
			t.Fatalf("notice=%+v", notice)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("notice not delivered")
	}
	session.Close()
	select {
	case err := <-failed:
		if err == nil {
			t.Fatal("request on a dropped link must fail")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pending request hung after the link dropped")
	}
	select {
	case <-served:
	case <-time.After(3 * time.Second):
		t.Fatal("host side kept serving a dropped link")
	}
	var _ net.Conn = conn
}
