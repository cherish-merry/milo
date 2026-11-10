package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type RuntimeModel struct {
	Value         string `json:"value"`
	DisplayName   string `json:"display_name"`
	ResolvedModel string `json:"resolved_model,omitempty"`
}

type RuntimeModels struct {
	Models       []RuntimeModel `json:"models"`
	DefaultModel string         `json:"default_model"`
}

var ErrModelDiscovery = errors.New("local model discovery failed")

func (a ClaudeCodeAgent) DiscoverModels(ctx context.Context, workspace string) (RuntimeModels, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	model, runner, err := configuredModelRunner(a.Settings, "claude-code", a.Model, a.Runner)
	if err != nil {
		return RuntimeModels{}, ErrModelDiscovery
	}
	duplex, ok := runner.(DuplexProcessRunner)
	if !ok {
		return RuntimeModels{}, ErrModelDiscovery
	}
	binary := a.Binary
	if binary == "" {
		binary = "claude"
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--disable-slash-commands", "--settings", `{"disableAllHooks":true}`}
	args = appendModel(args, "", model)
	result := RuntimeModels{DefaultModel: model}
	const requestID = "milo-model-discovery"
	_, err = duplex.RunDuplex(ctx, binary, args, workspace, func(_ context.Context, send func(any) error, line []byte) error {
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
						Value         string `json:"value"`
						DisplayName   string `json:"displayName"`
						ResolvedModel string `json:"resolvedModel"`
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
			result.Models = append(result.Models, RuntimeModel{Value: value, DisplayName: name, ResolvedModel: item.ResolvedModel})
		}
		return errClaudeTurnComplete
	})
	if err != nil || ctx.Err() != nil || len(result.Models) == 0 {
		return RuntimeModels{}, ErrModelDiscovery
	}
	return result, nil
}

// DiscoverModels 通过 Codex app-server 的 model/list 读取本机可用模型，与官方客户端使用同一目录。
func (a CodexAgent) DiscoverModels(ctx context.Context, workspace string) (RuntimeModels, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	model := ""
	if a.Settings != nil {
		config, err := a.Settings.Load("codex")
		if err != nil {
			return RuntimeModels{}, ErrModelDiscovery
		}
		model = config.Model
	}
	runner := a.Runner
	if runner == nil {
		runner = OSProcessRunner{}
	}
	duplex, ok := runner.(DuplexProcessRunner)
	if !ok {
		return RuntimeModels{}, ErrModelDiscovery
	}
	binary := a.Binary
	if binary == "" {
		binary = "codex"
	}
	result := RuntimeModels{DefaultModel: model}
	complete := false
	_, err := duplex.RunDuplex(ctx, binary, []string{"app-server", "--stdio"}, workspace, func(_ context.Context, send func(any) error, line []byte) error {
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
					Model       string `json:"model"`
					DisplayName string `json:"displayName"`
					Hidden      bool   `json:"hidden"`
					IsDefault   bool   `json:"isDefault"`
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
				result.Models = append(result.Models, RuntimeModel{Value: id, DisplayName: name})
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
		return RuntimeModels{}, ErrModelDiscovery
	}
	// 自定义连接配置的模型不一定在官方目录里，仍需可选。
	if result.DefaultModel != "" && !containsRuntimeModel(result.Models, result.DefaultModel) {
		result.Models = append(result.Models, RuntimeModel{Value: result.DefaultModel, DisplayName: result.DefaultModel})
	}
	return result, nil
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
