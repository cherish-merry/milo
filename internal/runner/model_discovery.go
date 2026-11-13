package runner

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// 模型走的连接：CLI 自己的配置和登录，或 Milo 设置里的自定义连接。
const (
	ConnectionNative = "native"
	ConnectionCustom = "custom"
)

type RuntimeModel struct {
	Value         string `json:"value"`
	DisplayName   string `json:"display_name"`
	ResolvedModel string `json:"resolved_model,omitempty"`
	Connection    string `json:"connection,omitempty"`
	// Efforts 是模型支持的思考强度，按 CLI 给出的顺序（由低到高）；为空表示不支持选择。
	Efforts []string `json:"efforts,omitempty"`
	// DefaultEffort 是 CLI 目录标注的默认强度；本机配置可能另有设置，未知时为空。
	DefaultEffort string `json:"default_effort,omitempty"`
}

type RuntimeModels struct {
	Models       []RuntimeModel `json:"models"`
	DefaultModel string         `json:"default_model"`
	// MissingEnv 是原生连接要求、但后端环境和登录 shell 里都没有的环境变量；这时走原生连接的模型无法运行。
	MissingEnv string `json:"missing_env,omitempty"`
}

var ErrModelDiscovery = errors.New("local model discovery failed")

// claudeDefaultModel 是 Claude Code 目录里「默认模型」的标识。
const claudeDefaultModel = "default"

// claudeConnection 是一轮调用用的连接。
type claudeConnection struct {
	// model 是传给 --model 的模型；为空时沿用 CLI 自己的默认选择。
	model  string
	runner ProcessRunner
	// custom 表示走 Milo 自定义连接。
	custom bool
	// customModel 是自定义连接对应的目录标识：配置的模型，没配模型时是默认模型；没有自定义连接时为空。
	customModel string
}

// connection 与 Codex 一致：自定义连接只属于它配置的模型（没配模型时属于默认模型），
// 不指定模型时也走自定义连接；选目录里的其他模型时沿用本机 Claude Code 自己的配置和登录，
// 避免把自定义连接的地址和密钥用到别的模型上。
func (a ClaudeCodeAgent) connection(model string, runner ProcessRunner) (claudeConnection, error) {
	if runner == nil {
		runner = OSProcessRunner{}
	}
	configuredModel, configuredRunner, err := configuredModelRunner(a.Settings, "claude-code", "", runner)
	if err != nil {
		return claudeConnection{}, err
	}
	model = strings.TrimSpace(model)
	if _, custom := configuredRunner.(modelConfiguredRunner); custom {
		customModel := configuredModel
		if customModel == "" {
			customModel = claudeDefaultModel
		}
		if model == "" || model == customModel {
			return claudeConnection{model: configuredModel, runner: configuredRunner, custom: true, customModel: customModel}, nil
		}
		return claudeConnection{model: model, runner: runner, customModel: customModel}, nil
	}
	if model == "" {
		model = configuredModel
	}
	if model == "" {
		model = a.Model
	}
	return claudeConnection{model: model, runner: runner}, nil
}

func (a ClaudeCodeAgent) DiscoverModels(ctx context.Context, workspace string) (RuntimeModels, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// 目录总是用本机 Claude Code 自己的配置读取；自定义连接配置的模型另外补进来。
	defaults, err := a.connection("", a.Runner)
	if err != nil {
		return RuntimeModels{}, ErrModelDiscovery
	}
	model, runner, customModel := defaults.model, defaults.runner, defaults.customModel
	result := RuntimeModels{DefaultModel: model}
	if defaults.custom {
		result.DefaultModel = customModel
		model, runner = a.Model, a.Runner
		if runner == nil {
			runner = OSProcessRunner{}
		}
	}
	result.Models = a.nativeModels(ctx, workspace, model, runner)
	if result.Models == nil && customModel == "" {
		return RuntimeModels{}, ErrModelDiscovery
	}
	// 本机目录读不到时，自定义连接的模型仍然能用。
	if customModel != "" {
		for index := range result.Models {
			if result.Models[index].Value == customModel {
				result.Models[index].Connection = ConnectionCustom
			}
		}
		if !containsRuntimeModel(result.Models, customModel) {
			result.Models = append(result.Models, RuntimeModel{Value: customModel, DisplayName: customModel, Connection: ConnectionCustom})
		}
	}
	return result, nil
}

// nativeModels 读本机 Claude Code 初始化响应里的模型目录；读不到时返回 nil。
func (a ClaudeCodeAgent) nativeModels(ctx context.Context, workspace, model string, runner ProcessRunner) []RuntimeModel {
	duplex, ok := runner.(DuplexProcessRunner)
	if !ok {
		return nil
	}
	binary := a.Binary
	if binary == "" {
		binary = "claude"
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--disable-slash-commands", "--settings", `{"disableAllHooks":true}`}
	args = appendModel(args, "", model)
	var models []RuntimeModel
	const requestID = "milo-model-discovery"
	_, err := duplex.RunDuplex(ctx, binary, args, workspace, func(_ context.Context, send func(any) error, line []byte) error {
		if line == nil {
			return send(map[string]any{"type": "control_request", "request_id": requestID, "request": map[string]any{"subtype": "initialize", "hooks": map[string]any{}}})
		}
		var message struct {
			Type     string `json:"type"`
			Response struct {
				RequestID string `json:"request_id"`
				Subtype   string `json:"subtype"`
				Response  struct {
					Models []struct {
						Value                 string   `json:"value"`
						DisplayName           string   `json:"displayName"`
						ResolvedModel         string   `json:"resolvedModel"`
						SupportsEffort        bool     `json:"supportsEffort"`
						SupportedEffortLevels []string `json:"supportedEffortLevels"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &message) != nil {
			return ErrModelDiscovery
		}
		if message.Type == "control_request" || message.Type == "result" {
			return ErrModelDiscovery
		}
		if message.Type != "control_response" {
			return nil
		}
		response := message.Response
		if response.RequestID != requestID || response.Subtype != "success" || len(response.Response.Models) == 0 || len(response.Response.Models) > 200 {
			return ErrModelDiscovery
		}
		seen := map[string]bool{}
		for _, item := range response.Response.Models {
			value, name := strings.TrimSpace(item.Value), strings.TrimSpace(item.DisplayName)
			if value == "" || !ValidTaskModel(value) || !ValidTaskModel(name) || !ValidTaskModel(item.ResolvedModel) {
				return ErrModelDiscovery
			}
			if seen[value] {
				continue
			}
			seen[value] = true
			if name == "" {
				name = value
			}
			model := RuntimeModel{Value: value, DisplayName: name, ResolvedModel: item.ResolvedModel, Connection: ConnectionNative}
			if item.SupportsEffort {
				model.Efforts = validEfforts(item.SupportedEffortLevels)
			}
			models = append(models, model)
		}
		return errClaudeTurnComplete
	})
	if err != nil || ctx.Err() != nil || len(models) == 0 {
		return nil
	}
	return models
}

// DiscoverModels 通过 Codex app-server 的 model/list 读取本机可用模型，与官方客户端使用同一目录。
func (a CodexAgent) DiscoverModels(ctx context.Context, workspace string) (RuntimeModels, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	model, customModel := "", ""
	if a.Settings != nil {
		config, err := a.Settings.Load("codex")
		if err != nil {
			return RuntimeModels{}, ErrModelDiscovery
		}
		model = config.Model
		if config.Provider != "native" {
			customModel = config.Model
		}
	}
	runner := a.Runner
	if runner == nil {
		runner = OSProcessRunner{}
	}
	result := RuntimeModels{DefaultModel: model}
	// 目录来自本机 Codex 自己的配置；它要求的变量缺失时仍读目录（Codex 会用缓存），但标出原生模型暂不可用。
	native, err := withCodexNativeEnvironment(ctx, runner)
	if missing, ok := err.(*MissingEnvironmentError); ok {
		result.MissingEnv = missing.Name
	} else if err != nil {
		return RuntimeModels{}, ErrModelDiscovery
	} else {
		runner = native
	}
	duplex, ok := runner.(DuplexProcessRunner)
	if !ok {
		return RuntimeModels{}, ErrModelDiscovery
	}
	binary := a.Binary
	if binary == "" {
		binary = "codex"
	}
	complete := false
	_, err = duplex.RunDuplex(ctx, binary, []string{"app-server", "--stdio"}, workspace, func(_ context.Context, send func(any) error, line []byte) error {
		if line == nil {
			return send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "milo", "version": "1"}}})
		}
		var message codexRPCMessage
		if json.Unmarshal(line, &message) != nil {
			return ErrModelDiscovery
		}
		if len(message.Error) > 0 && string(message.Error) != "null" {
			return ErrModelDiscovery
		}
		// 通知和服务端请求与模型列表无关。
		if message.Method != "" || len(message.ID) == 0 {
			return nil
		}
		switch string(message.ID) {
		case "1":
			if err := send(map[string]any{"method": "initialized"}); err != nil {
				return err
			}
			return send(map[string]any{"id": 2, "method": "model/list", "params": map[string]any{}})
		case "2":
			var value struct {
				Data []struct {
					Model                     string `json:"model"`
					DisplayName               string `json:"displayName"`
					Hidden                    bool   `json:"hidden"`
					IsDefault                 bool   `json:"isDefault"`
					SupportedReasoningEfforts []struct {
						ReasoningEffort string `json:"reasoningEffort"`
					} `json:"supportedReasoningEfforts"`
					DefaultReasoningEffort string `json:"defaultReasoningEffort"`
				} `json:"data"`
			}
			if json.Unmarshal(message.Result, &value) != nil || len(value.Data) > 200 {
				return ErrModelDiscovery
			}
			fallback := ""
			for _, item := range value.Data {
				id, name := strings.TrimSpace(item.Model), strings.TrimSpace(item.DisplayName)
				if item.Hidden || id == "" || !ValidTaskModel(id) || !ValidTaskModel(name) {
					continue
				}
				if name == "" {
					name = id
				}
				efforts := make([]string, 0, len(item.SupportedReasoningEfforts))
				for _, effort := range item.SupportedReasoningEfforts {
					efforts = append(efforts, effort.ReasoningEffort)
				}
				model := RuntimeModel{Value: id, DisplayName: name, Connection: ConnectionNative, Efforts: validEfforts(efforts)}
				if len(model.Efforts) > 0 && ValidEffort(item.DefaultReasoningEffort) {
					model.DefaultEffort = item.DefaultReasoningEffort
				}
				result.Models = append(result.Models, model)
				if item.IsDefault && fallback == "" {
					fallback = id
				}
			}
			if result.DefaultModel == "" {
				result.DefaultModel = fallback
			}
			complete = true
			return errClaudeTurnComplete
		}
		return nil
	})
	if !complete || len(result.Models) == 0 || (err != nil && ctx.Err() != nil) {
		// 原生连接缺变量、目录也读不到时，自定义连接的模型仍然能用。
		if result.MissingEnv == "" || customModel == "" {
			return RuntimeModels{}, ErrModelDiscovery
		}
		result.Models = nil
	}
	// 自定义连接配置的模型不一定在官方目录里，仍需可选；同名的目录模型也改走自定义连接（见 CodexAgent.connection）。
	if customModel != "" {
		for index := range result.Models {
			if result.Models[index].Value == customModel {
				result.Models[index].Connection = ConnectionCustom
			}
		}
		if !containsRuntimeModel(result.Models, customModel) {
			result.Models = append(result.Models, RuntimeModel{Value: customModel, DisplayName: customModel, Connection: ConnectionCustom})
		}
	} else if result.DefaultModel != "" && !containsRuntimeModel(result.Models, result.DefaultModel) {
		result.Models = append(result.Models, RuntimeModel{Value: result.DefaultModel, DisplayName: result.DefaultModel, Connection: ConnectionNative})
	}
	return result, nil
}

// validEfforts 去掉形状不对或重复的档位，最多保留 8 个。
func validEfforts(levels []string) []string {
	var efforts []string
	for _, level := range levels {
		if level != "" && ValidEffort(level) && !slices.Contains(efforts, level) && len(efforts) < 8 {
			efforts = append(efforts, level)
		}
	}
	return efforts
}

func containsRuntimeModel(models []RuntimeModel, value string) bool {
	for _, model := range models {
		if model.Value == value {
			return true
		}
	}
	return false
}

// ValidTaskModel 只接受长度有限、不含控制字符的模型名。
func ValidTaskModel(model string) bool {
	return len(model) <= 256 && utf8.ValidString(model) && strings.IndexFunc(model, unicode.IsControl) < 0
}
