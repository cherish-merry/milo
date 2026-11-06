package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/flowhub/registry"
	"github.com/milo-dev/milo/internal/flowhub/server"
)

func main() {
	fs := flag.NewFlagSet("flowhub", flag.ExitOnError)
	data := fs.String("data", ".flowhub-data", "FlowHub data directory")
	addr := fs.String("addr", "127.0.0.1", "listen host or IP; use 0.0.0.0 or :: to listen on all interfaces")
	port := fs.Int("port", 8770, "listen port")
	openPublish := fs.Bool("insecure-open-publish", false, "allow anyone to publish when FLOWHUB_PUBLISH_TOKEN is unset (local development only)")
	_ = fs.Parse(os.Args[1:])
	if *port < 1 || *port > 65535 {
		fatal(errors.New("invalid port"))
	}
	host := strings.Trim(strings.TrimSpace(*addr), "[]")
	if host == "" || strings.Contains(host, ":") && net.ParseIP(host) == nil {
		fatal(errors.New("invalid -addr: pass a host or IP without a port and use -port for the port"))
	}
	store, err := registry.New(*data)
	if err != nil {
		fatal(err)
	}
	token := strings.TrimSpace(os.Getenv("FLOWHUB_PUBLISH_TOKEN"))
	address := net.JoinHostPort(host, strconv.Itoa(*port))
	switch {
	case token == "" && *openPublish:
		log.Printf("WARNING: -insecure-open-publish is set and FLOWHUB_PUBLISH_TOKEN is empty: anyone who can reach %s can publish Flows without authentication", address)
	case token == "":
		log.Printf("publishing is disabled: set FLOWHUB_PUBLISH_TOKEN to allow authenticated publishing (browsing and downloads stay available)")
	case *openPublish:
		log.Printf("-insecure-open-publish ignored: FLOWHUB_PUBLISH_TOKEN is set, publishing requires the token")
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		log.Printf("WARNING: listening on non-loopback address %s over plain HTTP; serve FlowHub behind HTTPS so publish tokens are not sent in clear text", address)
	}
	handler := server.Server{Store: store, PublishToken: token, OpenPublish: *openPublish}.Handler()
	httpServer := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10}
	fmt.Printf("FlowHub listening on http://%s\n", address)
	fatal(httpServer.ListenAndServe())
}
func fatal(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
