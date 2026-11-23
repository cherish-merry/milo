package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/datadir"
	"github.com/milo-dev/milo/internal/platform"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/server"
	"github.com/milo-dev/milo/internal/webui"
)

func main() {
	err := run(os.Args[1:], os.Stdout)
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "error:", err)
	// A double-clicked bundle has no terminal, so the failure needs a window.
	if launchedFromBundle() {
		reportClientFailure(err)
	}
	os.Exit(1)
}

func run(args []string, out io.Writer) error {
	if len(args) == 1 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		usage(out)
		return nil
	}
	// Finder launches the bundle with no command of its own; inside a bundle the
	// client is the only sensible behaviour.
	if (len(args) == 0 || strings.HasPrefix(args[0], "-")) && launchedFromBundle() {
		return clientApp(bundleArgs(args), out)
	}
	if len(args) == 0 {
		return errors.New("supported commands: serve, app, agentd, infer, dispatch; use milo help")
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], out)
	case "app":
		return clientApp(args[1:], out)
	case "agentd":
		return agentd(args[1:], out)
	case "infer":
		return infer(args[1:], out)
	case "dispatch":
		return dispatch(args[1:], out)
	}
	return errors.New("supported commands: serve, app, agentd, infer, dispatch; use milo help")
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "Usage: milo serve [-data DIR] [-port PORT] [-project DIR] [-remote [-agent-listen ADDR] [-remote-only]] [-proxy-tools]")
	fmt.Fprintln(w, "       milo app [-data DIR] [-port PORT] [-no-open]")
	fmt.Fprintln(w, "       milo agentd -server URL [-device NAME] [-root DIR]... [-data DIR]")
	fmt.Fprintln(w, "       milo infer -config infer.yaml        (inference server: runs the agent, tools run on the user's computer)")
	fmt.Fprintln(w, "       milo dispatch -config dispatch.yaml  (dispatcher: routes each turn to an inference server)")
	fmt.Fprintln(w, "       milo dispatch token -name NAME       (create a user token)")
	fmt.Fprintln(w, "       milo dispatch admin-password -config dispatch.yaml  (reset the admin console password)")
}

func ignoreTermination(signal os.Signal, activeTasks int) bool {
	return signal != nil && signal == platform.TerminateSignal() && activeTasks > 0
}

// shutdownRequests 让进程内的其他部分（例如桌面外壳关闭 stdin）请求与 Ctrl+C
// 相同的正常退出路径：先停掉活动回合，再关闭 HTTP，最后释放数据目录锁。
var shutdownRequests = make(chan struct{}, 1)

func requestShutdown() {
	select {
	case shutdownRequests <- struct{}{}:
	default:
	}
}

// serverOptions carries one local server start-up; the packaged client and the
// developer command differ only in these values.
type serverOptions struct {
	dataDir        string
	projectRoot    string
	port           int
	debugPrompts   bool
	openBrowser    bool
	singleInstance bool
	// desktop 表示在桌面外壳里运行：登录完成后在输出里写一行，外壳读到后把窗口切到前台。
	desktop     bool
	remote      bool
	agentToken  string
	agentListen string
	remoteOnly  bool
	proxyTools  bool
}

func serve(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	debugPrompts := fs.Bool("debug-prompts", true, "enable local prompt viewing and live editing")
	data := fs.String("data", defaultDataDir(), "data directory (development override), defaults to ~/.milo")
	open := fs.Bool("open", false, "open the bundled interface in the default browser")
	port := fs.Int("port", 8766, "listen port, 0 picks a free one")
	project := fs.String("project", ".", "project root")
	remote := fs.Bool("remote", false, "run task tools on devices connected with milo agentd (token from MILO_AGENT_TOKEN)")
	agentListen := fs.String("agent-listen", "", "extra address that only accepts agentd connections, e.g. 0.0.0.0:8767")
	remoteOnly := fs.Bool("remote-only", false, "with -remote, run tasks only on connected devices, never on this machine")
	proxyTools := fs.Bool("proxy-tools", false, "route local task tools through the tool bridge, as remote mode does")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("serve accepts no arguments and requires a valid port")
	}
	token := os.Getenv("MILO_AGENT_TOKEN")
	if *remote && token == "" {
		return errors.New("-remote needs MILO_AGENT_TOKEN, the shared secret agentd connects with")
	}
	if (*agentListen != "" || *remoteOnly) && !*remote {
		return errors.New("-agent-listen and -remote-only require -remote")
	}
	return runServer(serverOptions{dataDir: *data, projectRoot: *project, port: *port, debugPrompts: *debugPrompts, openBrowser: *open, remote: *remote, agentToken: token, agentListen: *agentListen, remoteOnly: *remoteOnly, proxyTools: *proxyTools}, out)
}

func runServer(opts serverOptions, out io.Writer) error {
	baseDir, err := filepath.Abs(opts.dataDir)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(baseDir, 0o700); err != nil {
		return err
	}
	// opts.dataDir 是默认数据目录；在设置里换过目录时，这里按记下的指向改用新目录。
	dataDir, dataDirWarning := datadir.Resolve(baseDir)
	if dataDirWarning != "" {
		fmt.Fprintf(out, "Milo: %s\n", dataDirWarning)
	}
	projectRoot, err := filepath.Abs(opts.projectRoot)
	if err != nil {
		return err
	}
	projectRoot, err = filepath.EvalSymlinks(projectRoot)
	if err != nil {
		return err
	}
	// 同一数据目录只允许一个后端：多个进程会互相覆盖任务快照，且只看得到本进程的活动回合。
	release, owner, err := claimInstance(dataDir)
	if err != nil {
		return err
	}
	if release == nil {
		if !opts.singleInstance {
			return fmt.Errorf("data directory %s is already used by another Milo backend (port %d); stop it or choose a different -data", dataDir, owner.Port)
		}
		// 另一个实例占着数据目录。它带界面就把窗口交给它；探测不到它时也照旧交过去，
		// 不因为一次探测失败拒绝启动。
		if served, probeErr := owner.servesInterface(); probeErr != nil || served {
			fmt.Fprintf(out, "Milo is already running on http://127.0.0.1:%d\n", owner.Port)
			if opts.openBrowser && owner.Port > 0 {
				openInterface(owner.Port)
			}
			return nil
		}
		// 占着目录的是没编入前端的后端（开发用的 milo serve）。交过去只会得到一个 404 页，
		// 所以改为复用它：界面由本进程自带的前端提供，接口原样转发，任务和设置都还是它的。
		return runInterfaceFront(opts, dataDir, owner, out)
	}
	defer release()
	service := server.New(dataDir, projectRoot)
	service.BaseDir, service.DataDirWarning = baseDir, dataDirWarning
	if opts.desktop {
		service.Desktop = true
		service.Activate = func() { fmt.Fprintln(out, server.ActivateWindowLine) }
	}
	if opts.debugPrompts {
		if err := service.EnableDebugPrompts(); err != nil {
			return err
		}
	}
	if opts.remote {
		if err := service.EnableRemote(opts.agentToken); err != nil {
			return err
		}
		if opts.remoteOnly {
			service.DisableLocalTasks()
		}
	}
	if opts.proxyTools {
		service.EnableToolProxy()
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", opts.port))
	if err != nil {
		return err
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	service.SetBridgeBase(fmt.Sprintf("http://127.0.0.1:%d", port))
	if opts.agentListen != "" {
		agentListener, err := net.Listen("tcp", opts.agentListen)
		if err != nil {
			return err
		}
		defer agentListener.Close()
		agentMux := http.NewServeMux()
		agentMux.Handle("GET /api/agent/connect", service.AgentHandler())
		go (&http.Server{Handler: agentMux, ReadHeaderTimeout: 10 * time.Second}).Serve(agentListener)
		fmt.Fprintf(out, "Milo agent endpoint listening on %s\n", agentListener.Addr())
	}
	if err := publishInstance(dataDir, port); err != nil {
		return err
	}
	defer os.Remove(instanceStatePath(dataDir))
	fmt.Fprintf(out, "Milo App backend listening on http://127.0.0.1:%d\n", port)
	if opts.remote {
		fmt.Fprintf(out, "Remote execution enabled; connect a device with: milo agentd -server http://127.0.0.1:%d\n", port)
	}
	// 升级后把历史任务内嵌的事件搬进事件日志，让列表和界面刷新不必解析整段对话；
	// 在后台进行，不阻塞启动，单个任务失败也只记录。
	go func() {
		if migrated, migrateErr := service.Store.MigrateTaskEvents(); migrateErr != nil {
			fmt.Fprintf(os.Stderr, "milo: task event migration failed: %v\n", migrateErr)
		} else if migrated > 0 {
			fmt.Fprintf(os.Stderr, "milo: migrated %d task(s) to the event log\n", migrated)
		}
		// 事件迁移之后再把内嵌在 task.json 里的产出副本搬成文件（原文件备份为 task.json.pre-artifacts）。
		if migrated, migrateErr := service.Store.MigrateTaskArtifacts(); migrateErr != nil {
			fmt.Fprintf(os.Stderr, "milo: artifact migration failed: %v\n", migrateErr)
		} else if migrated > 0 {
			fmt.Fprintf(os.Stderr, "milo: moved captured artifacts of %d task(s) out of task.json\n", migrated)
		}
	}()
	server := &http.Server{Handler: rootHandler(service), ReadHeaderTimeout: 10 * time.Second}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()
	if opts.openBrowser {
		openInterface(port)
	}
	// 先停掉进行中的回合（结束其进程组并记录停止），再关 HTTP；否则 Agent 子进程会脱离后端继续运行。
	stop := func() error {
		if left := service.StopActiveTurns(10 * time.Second); left > 0 {
			fmt.Fprintf(out, "%d task(s) did not finish stopping before shutdown.\n", left)
		}
		// 空闲留着复用的运行器进程一并结束。
		runner.CloseACPPool()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(ctx)
	}
	return serveUntilStopped(serverDone, nil, stop, service.ActiveTaskCount, out)
}

// serveUntilStopped 等服务自行结束、收到进程内的退出请求或终止信号，然后用 stop 收尾。
// activeTasks 不为 nil 时，有活动任务期间忽略 SIGTERM（Ctrl+C 不受影响）；
// until 不为 nil 时，它关闭也触发收尾（界面入口所转发的后端退出了）。
func serveUntilStopped(serverDone <-chan error, until <-chan struct{}, stop func() error, activeTasks func() int, out io.Writer) error {
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, platform.TermSignals()...)
	defer signal.Stop(signals)
	for {
		select {
		case err := <-serverDone:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-until:
			until = nil
			if err := stop(); err != nil {
				return err
			}
		case <-shutdownRequests:
			if err := stop(); err != nil {
				return err
			}
		case received := <-signals:
			if activeTasks != nil {
				if active := activeTasks(); ignoreTermination(received, active) {
					fmt.Fprintf(out, "Ignored SIGTERM while %d task(s) are active; stop them first or use Ctrl+C.\n", active)
					continue
				}
			}
			if err := stop(); err != nil {
				return err
			}
		}
	}
}

// runInterfaceFront 让没有界面的后端也能在桌面窗口里用：本进程不接管数据目录，只在自己的端口上
// 用自带的前端出界面，接口转发给占着目录的那个后端。它退出后这里跟着结束，窗口回到加载页说明原因。
func runInterfaceFront(opts serverOptions, dataDir string, owner instance, out io.Writer) error {
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", opts.port))
	if err != nil {
		return err
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	// 外壳从这一行取第一个地址作为窗口地址，所以本进程的端口在前。
	fmt.Fprintf(out, "Milo interface listening on http://127.0.0.1:%d, forwarding requests to the backend on http://127.0.0.1:%d (pid %d)\n", port, owner.Port, owner.PID)
	server := &http.Server{Handler: interfaceFront(owner), ReadHeaderTimeout: 10 * time.Second}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()
	if opts.openBrowser {
		openInterface(port)
	}
	gone := watchInstance(dataDir, owner, func() {
		// 这一行会出现在窗口的「本地服务已停止」页上，说明为什么要重新打开。
		fmt.Fprintf(out, "Milo: 正在使用的后端 http://127.0.0.1:%d（进程 %d）已退出，这个窗口没有后端可用了；重新打开 Milo 即可\n", owner.Port, owner.PID)
	})
	stop := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(ctx)
	}
	return serveUntilStopped(serverDone, gone, stop, nil, out)
}

// interfaceFront 把接口转发给 owner，其余路径交给自带的前端，和 rootHandler 的划分一致。
func interfaceFront(owner instance) http.Handler {
	target := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", owner.Port)}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			// 后端按 Host 校验同源、拒绝带转发头的请求（见 server.localWorkspaceRequest）：
			// 保留浏览器发来的 Host，并且不调用 SetXForwarded。
			r.Out.Host = r.In.Host
		},
		// 任务事件是 SSE，逐条刷给浏览器。
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, "backend unavailable: "+err.Error(), http.StatusBadGateway)
		},
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", proxy)
	mux.Handle("/healthz", proxy)
	mux.Handle("/", webui.Handler())
	return mux
}

// instanceWatchInterval 是界面入口确认所转发的后端还在的间隔。
var instanceWatchInterval = time.Second

// watchInstance 定期确认 owner 还占着数据目录（进程存活且 client.json 仍指向它）；不在了就调用
// gone 并关闭返回的通道。后端重启会换进程号，也算一次退出，由下一次打开 Milo 重新接上。
func watchInstance(dataDir string, owner instance, gone func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			time.Sleep(instanceWatchInterval)
			if current := readInstance(dataDir); current.PID != owner.PID || current.Port != owner.Port {
				gone()
				return
			}
		}
	}()
	return done
}

// rootHandler keeps the API on its own prefixes and lets the bundled interface
// own every other path, so the browser talks to one same-origin server.
func rootHandler(service *server.Service) http.Handler {
	api := service.Handler()
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/healthz", api)
	mux.Handle("/", webui.Handler())
	return mux
}

// defaultDataDir 是 serve 的默认数据目录 ~/.milo；取不到主目录时退回当前目录下的 .milo-data。
func defaultDataDir() string {
	if dir, err := datadir.Default(); err == nil {
		return dir
	}
	return ".milo-data"
}
