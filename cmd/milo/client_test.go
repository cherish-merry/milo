package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/milo-dev/milo/internal/webui"
)

// ownerOf starts a server on the loopback interface and returns it as the
// instance a data directory would report.
func ownerOf(t *testing.T, handler http.Handler) instance {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	_, portText, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	return instance{PID: os.Getpid(), Port: port}
}

func TestServesInterfaceRecognisesBundledBackend(t *testing.T) {
	owner := ownerOf(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>milo</html>"))
	}))
	served, err := owner.servesInterface()
	if err != nil || !served {
		t.Fatalf("servesInterface() = %v, %v; want true for a backend answering with HTML", served, err)
	}
}

func TestServesInterfaceRejectsDevelopmentBackend(t *testing.T) {
	// A development backend is the real handler of a build without the bundle:
	// webui.Handler() answers 404 there, which is what the probe must detect.
	if webui.Available() {
		t.Skip("test binary carries the bundle; the development answer is not reachable")
	}
	owner := ownerOf(t, webui.Handler())
	served, err := owner.servesInterface()
	if err != nil || served {
		t.Fatalf("servesInterface() = %v, %v; want false for a backend without the bundle", served, err)
	}
}

func TestServesInterfaceReportsUnreachableOwner(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if _, err := (instance{Port: port}).servesInterface(); err == nil {
		t.Fatal("servesInterface() should fail when nothing listens, so the caller keeps handing over")
	}
}

func TestReadInstanceIgnoresDeadOwner(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "client.json"), []byte(`{"pid":2147483000,"port":4321}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if owner := readInstance(dir); owner.Port != 0 {
		t.Fatalf("readInstance() = %+v; a state file left by a dead process must not count", owner)
	}
	if err := publishInstance(dir, 4321); err != nil {
		t.Fatal(err)
	}
	if owner := readInstance(dir); owner.PID != os.Getpid() || owner.Port != 4321 {
		t.Fatalf("readInstance() = %+v; want this process on port 4321", owner)
	}
}
