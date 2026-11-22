package server

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/task"
)

// runtimeDiscoveryTTL 是本地 CLI 探测结果的有效期。探测（各 CLI 的 --help）要启动进程，
// dsh 冷启动加载 ACP profile 要数秒到十几秒；结果只在 CLI 装上、卸载、升级时才会变，所以缓存起来，
// 每次用之前只核对一次可执行文件（路径、大小、修改时间），变了就重新探测。
const runtimeDiscoveryTTL = 10 * time.Minute

// runtimeCache 缓存本地运行时的发现结果；并发请求共用同一次探测。
type runtimeCache struct {
	mu          sync.Mutex
	providers   task.TaskProviders
	fingerprint string
	at          time.Time
	probing     chan struct{}
}

// runtimeFingerprint 概括所有被探测 CLI 的位置和版本痕迹；PATH 改变也会让它变化。
func runtimeFingerprint(binaries []string) string {
	var b strings.Builder
	b.WriteString(os.Getenv("PATH"))
	for _, name := range binaries {
		b.WriteByte('\x00')
		b.WriteString(name)
		path, err := exec.LookPath(name)
		if err != nil {
			b.WriteString("=missing")
			continue
		}
		b.WriteString("=" + path)
		if info, err := os.Stat(path); err == nil {
			b.WriteString(":" + strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10))
		}
	}
	return b.String()
}

// discoverRuntimes 返回本地运行时的发现结果。refresh 为真时（用户点刷新）丢弃缓存重新探测。
// 测试和嵌入方注入的 DiscoverRuntimes 不缓存，每次照常调用。
func (s *Service) discoverRuntimes(refresh bool) task.TaskProviders {
	if s.DiscoverRuntimes != nil {
		return s.DiscoverRuntimes(context.Background())
	}
	cache := s.runtimeCacheState()
	fingerprint := runtimeFingerprint(task.RuntimeBinaries(s.Agent))
	for {
		cache.mu.Lock()
		if !refresh && cache.providers != nil && cache.fingerprint == fingerprint && time.Since(cache.at) < runtimeDiscoveryTTL {
			providers := cache.providers
			cache.mu.Unlock()
			return providers
		}
		if wait := cache.probing; wait != nil {
			// 别的请求正在探测：等它的结果，不重复启动进程。
			cache.mu.Unlock()
			<-wait
			refresh = false
			continue
		}
		done := make(chan struct{})
		cache.probing = done
		cache.mu.Unlock()
		// 探测不跟随单个请求取消：结果供所有请求共用。各探测自带超时。
		providers := task.DiscoverTaskProviders(context.Background(), s.Agent)
		cache.mu.Lock()
		cache.providers, cache.fingerprint, cache.at, cache.probing = providers, fingerprint, time.Now(), nil
		cache.mu.Unlock()
		close(done)
		return providers
	}
}

// invalidateRuntimes 让下一次使用重新探测（例如模型设置改了 CLI 路径或环境）。
func (s *Service) invalidateRuntimes() {
	cache := s.runtimeCacheState()
	cache.mu.Lock()
	cache.providers = nil
	cache.mu.Unlock()
}

func (s *Service) runtimeCacheState() *runtimeCache {
	s.runtimeCacheOnce.Do(func() { s.runtimeCache = &runtimeCache{} })
	return s.runtimeCache
}
