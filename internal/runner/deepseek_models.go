package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// deepSeekDiscoveryDir 是读取模型目录用的固定目录：dsh 的每个会话都会持久化，
// 固定目录让目录读取一直复用同一个会话，不在 dsh 的会话列表里堆积空会话。
func deepSeekDiscoveryDir() (string, error) {
	dir := filepath.Join(os.TempDir(), "milo-deepseek-models")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}

// DiscoverModels 从 dsh ACP 会话的配置项读取模型目录：每个模型逐个选中一次，读出它支持的思考强度，
// 不调用模型，也不花费额度。workspace 不使用，见 deepSeekDiscoveryDir。
func (a DeepSeekAgent) DiscoverModels(ctx context.Context, _ string) (RuntimeModels, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	connection, err := a.connection()
	if err != nil {
		return RuntimeModels{}, ErrModelDiscovery
	}
	duplex, ok := a.runner().(DuplexProcessRunner)
	if !ok {
		return RuntimeModels{}, ErrModelDiscovery
	}
	dir, err := deepSeekDiscoveryDir()
	if err != nil {
		return RuntimeModels{}, ErrModelDiscovery
	}
	d := &deepSeekDiscovery{dir: dir, efforts: map[string]acpConfigOption{}, offered: map[string]bool{}}
	ctx = withProcessEnvironment(ctx, connection.environment(""))
	_, err = duplex.RunDuplex(ctx, a.binary(), []string{"--profile", "acp"}, dir, d.receive)
	if !d.complete || len(d.available()) == 0 || (err != nil && ctx.Err() != nil) {
		return RuntimeModels{}, ErrModelDiscovery
	}
	choices := d.available()
	groups := map[string]bool{}
	for _, choice := range choices {
		groups[choice.Group] = true
	}
	result := RuntimeModels{DefaultModel: d.defaultModel()}
	if connection.model != "" && d.offered[connection.model] {
		result.DefaultModel = connection.model
	}
	for _, choice := range choices {
		name := strings.TrimSpace(choice.Name)
		if name == "" {
			name = choice.Value
		}
		// 两条路由（账号、API key）下可能有同名模型，组名一起显示才分得清。
		if len(groups) > 1 && choice.GroupName != "" {
			name += " · " + choice.GroupName
		}
		if !ValidTaskModel(choice.Value) || !ValidTaskModel(name) {
			continue
		}
		model := RuntimeModel{Value: choice.Value, DisplayName: name, Connection: ConnectionNative}
		if effort, ok := d.efforts[choice.Value]; ok {
			levels := make([]string, 0, len(effort.choices()))
			for _, level := range effort.choices() {
				levels = append(levels, level.Value)
			}
			model.Efforts = validEfforts(levels)
			if len(model.Efforts) > 0 && ValidEffort(effort.CurrentValue) {
				model.DefaultEffort = effort.CurrentValue
			}
		}
		result.Models = append(result.Models, model)
	}
	if len(result.Models) == 0 {
		return RuntimeModels{}, ErrModelDiscovery
	}
	return result, nil
}

type deepSeekDiscovery struct {
	// seen 按出现顺序记录各次配置结果里的模型，offered 记录在「不是当前模型」时也出现过的：
	// dsh 会把不能用的当前模型（例如没有 API key 时的默认 API key 路由）照样列出，切走后就不再列出。
	seen     []acpChoice
	offered  map[string]bool
	dir      string
	send     func(any) error
	session  string
	resumed  bool
	models   acpConfigOption
	queue    []string
	current  string
	efforts  map[string]acpConfigOption
	seq      int
	complete bool
}

const (
	deepSeekDiscoveryResumeID = 10
	deepSeekDiscoveryNewID    = 11
)

func (d *deepSeekDiscovery) call(id int, method string, params any) error {
	return d.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

func (d *deepSeekDiscovery) newSession() error {
	return d.call(deepSeekDiscoveryNewID, "session/new", map[string]any{"cwd": d.dir, "mcpServers": []any{}})
}

func (d *deepSeekDiscovery) receive(_ context.Context, send func(any) error, line []byte) error {
	if line == nil {
		d.send = send
		return d.call(acpInitializeID, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "milo", "version": "1"}})
	}
	var message acpRPC
	if json.Unmarshal(line, &message) != nil {
		return ErrModelDiscovery
	}
	if message.Method != "" && len(message.ID) > 0 {
		// 目录读取不运行工具，其他请求一律拒绝。
		return d.send(map[string]any{"jsonrpc": "2.0", "id": message.ID, "error": map[string]any{"code": -32601, "message": "not supported"}})
	}
	if message.Method != "" || len(message.ID) == 0 {
		return nil
	}
	id, _ := strconv.Atoi(string(message.ID))
	if message.Error != nil {
		switch id {
		case deepSeekDiscoveryResumeID:
			// 复用的会话恢复不了（例如被 dsh 清理）就新建一个。
			return d.newSession()
		case acpCloseID:
			d.complete = true
			return errClaudeTurnComplete
		}
		if id > acpConfigBaseID {
			// 个别模型选不上时跳过它的思考强度，继续读其他模型。
			return d.next()
		}
		return ErrModelDiscovery
	}
	switch id {
	case acpInitializeID:
		return d.call(acpListID, "session/list", map[string]any{"cwd": d.dir})
	case acpListID:
		var value struct {
			Sessions []struct {
				SessionID string `json:"sessionId"`
			} `json:"sessions"`
		}
		if json.Unmarshal(message.Result, &value) == nil && len(value.Sessions) > 0 && value.Sessions[0].SessionID != "" {
			d.session = value.Sessions[0].SessionID
			return d.call(deepSeekDiscoveryResumeID, "session/resume", map[string]any{"sessionId": d.session, "cwd": d.dir, "mcpServers": []any{}})
		}
		return d.newSession()
	case deepSeekDiscoveryResumeID, deepSeekDiscoveryNewID:
		if id == deepSeekDiscoveryNewID {
			var value struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(message.Result, &value) != nil || value.SessionID == "" {
				return ErrModelDiscovery
			}
			d.session = value.SessionID
		}
		options, err := acpOptions(message.Result)
		if err != nil {
			return ErrModelDiscovery
		}
		model, ok := options["model"]
		if !ok {
			return ErrModelDiscovery
		}
		d.models = model
		d.record(model)
		if effort, ok := options["reasoning_effort"]; ok {
			d.efforts[model.CurrentValue] = effort
		}
		for _, choice := range model.choices() {
			if _, seen := d.efforts[choice.Value]; !seen && len(d.queue) < 32 {
				d.queue = append(d.queue, choice.Value)
			}
		}
		return d.next()
	case acpCloseID:
		d.complete = true
		return errClaudeTurnComplete
	}
	if id > acpConfigBaseID {
		if options, err := acpOptions(message.Result); err == nil {
			if model, ok := options["model"]; ok {
				d.record(model)
			}
			if effort, ok := options["reasoning_effort"]; ok {
				d.efforts[d.current] = effort
			}
		}
		return d.next()
	}
	return nil
}

// next 选中下一个还没读过思考强度的模型；都读完后关闭会话。
func (d *deepSeekDiscovery) next() error {
	if len(d.queue) > 0 {
		d.current, d.queue = d.queue[0], d.queue[1:]
		d.seq++
		return d.call(acpConfigBaseID+d.seq, "session/set_config_option", map[string]any{"sessionId": d.session, "configId": "model", "value": d.current})
	}
	return d.close()
}

func (d *deepSeekDiscovery) record(model acpConfigOption) {
	for _, choice := range model.choices() {
		known := false
		for _, seen := range d.seen {
			known = known || seen.Value == choice.Value
		}
		if !known {
			d.seen = append(d.seen, choice)
		}
		if choice.Value != model.CurrentValue {
			d.offered[choice.Value] = true
		}
	}
}

// defaultModel 是 Milo 不指定模型时实际会用的那个：dsh 的默认模型在 API key 路由上，这条路由能用就是它，
// 否则是账号下的第一个模型（与 acpTurn.configure 一致）。复用的会话记着上次选过的模型，
// 不代表 dsh 的默认值，所以不看会话的当前模型。
func (d *deepSeekDiscovery) defaultModel() string {
	choices := d.available()
	for _, group := range []string{deepSeekOfficialGroup, deepSeekAccountGroup} {
		for _, choice := range choices {
			if choice.Group == group {
				return choice.Value
			}
		}
	}
	if len(choices) > 0 {
		return choices[0].Value
	}
	return ""
}

// available 是确实能选的模型；只有一个模型、没有对照时就是它。
func (d *deepSeekDiscovery) available() []acpChoice {
	if len(d.seen) == 1 {
		return d.seen
	}
	var result []acpChoice
	for _, choice := range d.seen {
		if d.offered[choice.Value] {
			result = append(result, choice)
		}
	}
	return result
}

func (d *deepSeekDiscovery) close() error {
	return d.call(acpCloseID, "session/close", map[string]any{"sessionId": d.session})
}
