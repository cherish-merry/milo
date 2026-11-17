package runner

// WithAgentModelSettings 复制内置适配器并绑定设置，保留自定义适配器及其扩展方法。
func WithAgentModelSettings(agent Agent, store *ModelSettingsStore) Agent {
	switch a := agent.(type) {
	case ClaudeCodeAgent:
		a.Settings = store
		return a
	case *ClaudeCodeAgent:
		if a != nil {
			copy := *a
			copy.Settings = store
			return &copy
		}
	case CodexAgent:
		a.Settings = store
		return a
	case *CodexAgent:
		if a != nil {
			copy := *a
			copy.Settings = store
			return &copy
		}
	case GrokAgent:
		a.Settings = store
		return a
	case *GrokAgent:
		if a != nil {
			copy := *a
			copy.Settings = store
			return &copy
		}
	case DeepSeekAgent:
		a.Settings = store
		return a
	case *DeepSeekAgent:
		if a != nil {
			copy := *a
			copy.Settings = store
			return &copy
		}
	}
	return agent
}
