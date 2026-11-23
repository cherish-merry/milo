package main

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// recordedBackend stands in for a backend without the bundle and keeps what it
// was asked, so the tests can check what the front forwards.
type recordedBackend struct {
	mu       sync.Mutex
	requests []*http.Request
}

func (b *recordedBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	b.requests = append(b.requests, r.Clone(r.Context()))
	b.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTeapot)
	_, _ = w.Write([]byte(`{"path":"` + r.URL.Path + `"}`))
}

func (b *recordedBackend) seen() []*http.Request {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*http.Request(nil), b.requests...)
}

func TestInterfaceFrontForwardsAPIWithOriginIntact(t *testing.T) {
	backend := &recordedBackend{}
	front := httptest.NewServer(interfaceFront(ownerOf(t, backend)))
	defer front.Close()

	request, _ := http.NewRequest(http.MethodPost, front.URL+"/api/workspaces?x=1", strings.NewReader("{}"))
	request.Header.Set("Origin", front.URL)
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("X-Milo-Workspace", "1")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusTeapot {
		t.Fatalf("status = %d, want the backend's own status relayed", response.StatusCode)
	}
	var body [64]byte
	n, _ := response.Body.Read(body[:])
	if got := string(body[:n]); got != `{"path":"/api/workspaces"}` {
		t.Fatalf("body = %q, want the backend's answer", got)
	}

	seen := backend.seen()
	if len(seen) != 1 {
		t.Fatalf("backend saw %d requests, want 1", len(seen))
	}
	got := seen[0]
	frontHost := strings.TrimPrefix(front.URL, "http://")
	if got.Host != frontHost {
		t.Fatalf("backend saw Host %q, want the browser's %q so the same-origin check still holds", got.Host, frontHost)
	}
	if got.Header.Get("Origin") != front.URL || got.Header.Get("Sec-Fetch-Site") != "same-origin" || got.Header.Get("X-Milo-Workspace") != "1" {
		t.Fatalf("browser headers must pass through unchanged, got %v", got.Header)
	}
	for _, name := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if got.Header.Get(name) != "" {
			t.Fatalf("%s = %q; the backend rejects forwarded requests, so none may be added", name, got.Header.Get(name))
		}
	}
	if got.URL.RequestURI() != "/api/workspaces?x=1" {
		t.Fatalf("request URI = %q, want path and query kept", got.URL.RequestURI())
	}
}

func TestInterfaceFrontKeepsPagesLocal(t *testing.T) {
	backend := &recordedBackend{}
	front := httptest.NewServer(interfaceFront(ownerOf(t, backend)))
	defer front.Close()

	for _, path := range []string{"/", "/tasks/42", "/favicon.svg"} {
		response, err := http.Get(front.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode == http.StatusTeapot {
			t.Fatalf("%s reached the backend; pages must come from this process", path)
		}
	}
	response, err := http.Get(front.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusTeapot {
		t.Fatalf("/healthz status = %d, want it forwarded to the backend", response.StatusCode)
	}
	if seen := backend.seen(); len(seen) != 1 || seen[0].URL.Path != "/healthz" {
		t.Fatalf("backend saw %d requests, want only /healthz", len(seen))
	}
}

func TestInterfaceFrontStreamsEventsAsTheyArrive(t *testing.T) {
	release := make(chan struct{})
	backend := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data: first\n\n"))
		w.(http.Flusher).Flush()
		// Hold the response open: a buffering proxy would not deliver the first
		// event until this returns.
		<-release
		_, _ = w.Write([]byte("data: second\n\n"))
	})
	front := httptest.NewServer(interfaceFront(ownerOf(t, backend)))
	defer front.Close()
	defer close(release)

	response, err := http.Get(front.URL + "/api/tasks/1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(response.Body).ReadString('\n')
		lines <- line
	}()
	select {
	case line := <-lines:
		if line != "data: first\n" {
			t.Fatalf("first line = %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first event did not arrive while the stream stayed open; the proxy must not buffer")
	}
}

func TestWatchInstanceNoticesOwnerGone(t *testing.T) {
	previous := instanceWatchInterval
	instanceWatchInterval = 10 * time.Millisecond
	defer func() { instanceWatchInterval = previous }()

	dir := t.TempDir()
	if err := publishInstance(dir, 4321); err != nil {
		t.Fatal(err)
	}
	owner := readInstance(dir)
	announced := make(chan struct{})
	gone := watchInstance(dir, owner, func() { close(announced) })
	select {
	case <-gone:
		t.Fatal("watcher gave up while the owner was still published")
	case <-time.After(50 * time.Millisecond):
	}
	// A backend that exits cleanly removes its state file, as runServer does.
	if err := os.Remove(filepath.Join(dir, "client.json")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gone:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not notice the owner leaving")
	}
	select {
	case <-announced:
	default:
		t.Fatal("the reason must be announced before the channel closes")
	}
}
