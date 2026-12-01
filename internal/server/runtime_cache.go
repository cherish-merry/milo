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

// runtimeProbeRetry 是探测出错（超时、进程没起来）后的重测间隔：这类失败多半是机器一时繁忙，
// 不能像正常结果那样缓存 10 分钟，让已经在用的运行时整段时间都报不可用。
const runtimeProbeRetry = 30 * time.Second

// runtimeCache 缓存本地运行时的发现结果；并发请求共用同一次探测。
type runtimeCache struct {
	mu          sync.Mutex
	providers   task.TaskProviders
	fingerprint string
	at          time.Time
	// ttl 是这份结果的有效期：有运行时探测出错时缩短到 runtimeProbeRetry。
	ttl     time.Duration
	probing chan struct{}
	// last 是最近一次探测的结果，用户刷新或缓存作废后仍保留，供探测出错时沿用。
	last task.TaskProviders
}

// keepLastGood 把这次探测出错（probe_failed）的运行时换回上一次可用的结果；flaky 表示有运行时探测出错。
// 只认 probe_failed：没装、版本缺能力这类确定的结论照实生效。
func keepLastGood(fresh, previous task.TaskProviders) (task.TaskProviders, bool) {
	flaky := false
	merged := make(task.TaskProviders, len(fresh))
	for id, provider := range fresh {
		if provider.Info.Reason == "probe_failed" {
			flaky = true
			if old, ok := previous[id]; ok && old.Info.Available && old.Info.TaskCapable {
				provider = old
			}
		}
		merged[id] = provider
	}
	return merged, flaky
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
		if !refresh && cache.providers != nil && cache.fingerprint == fingerprint && time.Since(cache.at) < cache.ttl {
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
		// CLI 没变（指纹相同）时，探测出错的运行时沿用上一次成功的结果，并尽快重测。
		var previous task.TaskProviders
		if cache.fingerprint == fingerprint {
			previous = cache.last
		}
		providers, flaky := keepLastGood(providers, previous)
		ttl := runtimeDiscoveryTTL
		if flaky {
			ttl = runtimeProbeRetry
		}
		cache.providers, cache.fingerprint, cache.at, cache.ttl, cache.probing = providers, fingerprint, time.Now(), ttl, nil
		cache.last = providers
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
