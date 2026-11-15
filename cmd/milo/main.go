package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/datadir"
	"github.com/milo-dev/milo/internal/platform"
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
	if launchedFromBundle() || doubleClickStart() {
		reportClientFailure(err)
	}
	os.Exit(1)
}

// doubleClickStart 表示这次启动不带任何参数：Windows 上双击 exe 就是这种情形，
// 控制台窗口会随进程退出关闭，启动失败必须弹窗才看得到原因。
func doubleClickStart() bool {
	return runtime.GOOS == "windows" && len(os.Args) == 1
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
	// Windows 没有 bundle：双击 milo.exe 时参数为空，控制台会随进程退出立刻关闭，
	// 看上去就是"运行不了"。这里按桌面客户端启动，打开浏览器界面。
	if len(args) == 0 && runtime.GOOS == "windows" {
		return clientApp(nil, out)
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
	// quitWithWindow 表示界面是以独立应用窗口打开的：窗口关掉时本地服务也退出。
	quitWithWindow bool
	// allowPortableData 表示数据目录是默认值：默认目录创建不出来时允许退回 exe 旁边的便携目录。
	allowPortableData bool
}

// prepareDataDir 解析并创建数据目录。默认目录创建不出来（受限环境里未签名程序写不了
// %USERPROFILE%）、且允许退回时，改用 exe 旁边的便携目录；显式指定的目录不替换。
func prepareDataDir(dir string, allowPortable bool) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(abs, 0o700); err == nil {
		return abs, nil
	}
	fallback, ok := portableDataDir()
	if !allowPortable || !ok {
		return "", err
	}
	if fallbackErr := os.MkdirAll(fallback, 0o700); fallbackErr != nil {
		return "", err
	}
	fmt.Fprintf(os.Stderr, "milo: %s is not writable, using the portable data directory %s\n", abs, fallback)
	return fallback, nil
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
	dataExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "data" {
			dataExplicit = true
		}
	})
	return runServer(serverOptions{dataDir: *data, projectRoot: *project, port: *port, debugPrompts: *debugPrompts, openBrowser: *open, remote: *remote, agentToken: token, agentListen: *agentListen, remoteOnly: *remoteOnly, proxyTools: *proxyTools, allowPortableData: !dataExplicit}, out)
}

func runServer(opts serverOptions, out io.Writer) error {
	baseDir, err := prepareDataDir(opts.dataDir, opts.allowPortableData)
	if err != nil {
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
	release, running, err := claimInstance(dataDir)
	if err != nil {
		return err
	}
	if release == nil {
		if !opts.singleInstance {
			return fmt.Errorf("data directory %s is already used by another Milo backend (port %d); stop it or choose a different -data", dataDir, running)
		}
		// Another instance owns the data directory. 它的应用窗口还开着就什么都不做：
		// 重复双击不该再开一个窗口；窗口已经关了（或本来就退回系统浏览器）才打开界面。
		fmt.Fprintf(out, "Milo is already running on http://127.0.0.1:%d\n", running)
		if opts.openBrowser && running > 0 && !instanceWindowAlive(dataDir) {
			_, _ = openInterface(running, dataDir)
		}
		return nil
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
	}()
	server := &http.Server{Handler: rootHandler(service), ReadHeaderTimeout: 10 * time.Second}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(listener) }()
	if opts.openBrowser {
		proc, exited := openInterface(port, dataDir)
		if proc != nil && opts.quitWithWindow {
			// 关窗口即退出：和桌面外壳里的行为一致，下一次双击也能重新启动。
			if err := publishInstanceWindow(dataDir, port, proc.Pid); err != nil {
				fmt.Fprintf(out, "Milo: %v\n", err)
			}
			go func() {
				<-exited
				requestShutdown()
			}()
		}
	}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, platform.TermSignals()...)
	defer signal.Stop(signals)
	// 先停掉进行中的回合（结束其进程组并记录停止），再关 HTTP；否则 Agent 子进程会脱离后端继续运行。
	stop := func() error {
		if left := service.StopActiveTurns(10 * time.Second); left > 0 {
			fmt.Fprintf(out, "%d task(s) did not finish stopping before shutdown.\n", left)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(ctx)
	}
	for {
		select {
		case err := <-serverDone:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-shutdownRequests:
			if err := stop(); err != nil {
				return err
			}
		case received := <-signals:
			activeTasks := service.ActiveTaskCount()
			if ignoreTermination(received, activeTasks) {
				fmt.Fprintf(out, "Ignored SIGTERM while %d task(s) are active; stop them first or use Ctrl+C.\n", activeTasks)
				continue
			}
			if err := stop(); err != nil {
				return err
			}
		}
	}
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
