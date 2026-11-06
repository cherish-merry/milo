package executor

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Agent 是设备端：主动连到 Milo 服务，把收到的调用交给本机执行器，只允许访问 Roots 下的路径。
type Agent struct {
	Server string
	Token  string
	Device string
	Local  Local
	Logf   func(format string, args ...any)
}

// Run 断线后按退避重连，直到 ctx 结束。进行中的调用在断线时失败，不重放。
func (a Agent) Run(ctx context.Context) error {
	policy, err := RootsPolicy(a.Local.Roots)
	if err != nil {
		return err
	}
	backoff := time.Second
	for {
		started := time.Now()
		err := a.session(ctx, policy)
		if ctx.Err() != nil {
			return nil
		}
		var fatal *fatalError
		if errors.As(err, &fatal) {
			return fatal.err
		}
		if err == nil {
			err = errors.New("服务端关闭了连接")
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		a.Logf("连接断开：%v；%s 后重连", err, backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

type fatalError struct{ err error }

func (e *fatalError) Error() string { return e.err.Error() }

func (a Agent) session(ctx context.Context, policy PathPolicy) error {
	target, err := url.Parse(a.Server)
	if err != nil || target.Host == "" || target.Scheme != "http" && target.Scheme != "https" {
		return &fatalError{fmt.Errorf("invalid server URL %q", a.Server)}
	}
	host := target.Host
	if target.Port() == "" {
		if target.Scheme == "https" {
			host = net.JoinHostPort(target.Hostname(), "443")
		} else {
			host = net.JoinHostPort(target.Hostname(), "80")
		}
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var conn net.Conn
	if target.Scheme == "https" {
		conn, err = tls.DialWithDialer(dialer, "tcp", host, &tls.Config{ServerName: target.Hostname()})
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", host)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	request, err := http.NewRequest(http.MethodGet, strings.TrimSuffix(a.Server, "/")+"/api/agent/connect", nil)
	if err != nil {
		return &fatalError{err}
	}
	request.Header.Set("Authorization", "Bearer "+a.Token)
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", UpgradeProtocol)
	request.Header.Set("X-Milo-Device", a.Device)
	if err = request.Write(conn); err != nil {
		return err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusUnauthorized {
		return &fatalError{errors.New("服务拒绝了连接令牌，请检查 -token")}
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		return fmt.Errorf("server answered %s", response.Status)
	}
	a.Logf("已连接 %s，设备名 %s，允许目录 %s", a.Server, a.Device, strings.Join(a.Local.Roots, ", "))
	return Serve(ctx, reader, conn, a.Local, policy)
}
