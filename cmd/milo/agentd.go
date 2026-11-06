package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/milo-dev/milo/internal/executor"
)

type rootList []string

func (r *rootList) String() string     { return strings.Join(*r, ",") }
func (r *rootList) Set(v string) error { *r = append(*r, v); return nil }

// agentd 运行在用户的电脑上：主动连到 Milo 服务，在允许的目录里替任务读写文件、执行命令。
func agentd(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("agentd", flag.ContinueOnError)
	serverURL := fs.String("server", "", "Milo server URL, e.g. https://milo.example.com")
	host, _ := os.Hostname()
	device := fs.String("device", deviceName(host), "device name shown in Milo")
	home, _ := os.UserHomeDir()
	data := fs.String("data", filepath.Join(home, ".milo-agent"), "directory for task workspaces created on this device")
	var roots rootList
	fs.Var(&roots, "root", "directory the server may access (repeatable, defaults to your home directory)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *serverURL == "" {
		return errors.New("agentd requires -server and accepts no arguments")
	}
	token := os.Getenv("MILO_AGENT_TOKEN")
	if token == "" {
		return errors.New("agentd needs MILO_AGENT_TOKEN, the shared secret configured on the server")
	}
	dataDir, err := filepath.Abs(*data)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	if len(roots) == 0 {
		roots = rootList{home}
	}
	resolved := []string{}
	for _, root := range append(roots, dataDir) {
		abs, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		resolved = append(resolved, abs)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	logf := func(format string, args ...any) { fmt.Fprintf(out, "milo agentd: "+format+"\n", args...) }
	agent := executor.Agent{Server: *serverURL, Token: token, Device: *device, Local: executor.Local{Device: *device, DataDir: dataDir, Roots: resolved}, Logf: logf}
	return agent.Run(ctx)
}

// deviceName 把主机名整理成设备名允许的字符。
func deviceName(host string) string {
	host = strings.TrimSuffix(host, ".local")
	var b strings.Builder
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), "-.")
	if name == "" {
		return "device"
	}
	return name[:min(len(name), 64)]
}
