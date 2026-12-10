package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/milo-dev/milo/internal/runner"
)

// 手机上除了看任务和回话之外还能做的事（和 mobileRoutes 一起构成手机的白名单，没列的一律拒绝）：
//
//   - 管理任务：改名、置顶、归档和恢复、确认清单、继续执行、验收检查项、换模型 / 思考强度 / 权限模式。
//     不放行：删除任务、删除清单项和产出版本、复制任务，以及「完全访问」权限。
//   - 只读地看有哪些运行时和模型可选（界面上的模型面板要用）。模型设置里的密钥本来就不在接口返回里
//     （只说有没有配），这里也只放行读取，改设置仍然只能在电脑上做。

// mobileManageActions 是手机可以对任务做的管理操作。
var mobileManageActions = map[string]bool{
	"rename": true, "pin": true, "archive": true, "restore": true,
	"approve_plan": true, "resume": true, "set_check": true, "accept": true,
	"dismiss_item": true, "restore_item": true, "dismiss_new_task": true, "start_new_task": true,
	"set_model": true, "set_effort": true, "set_permission_mode": true,
}

// mobileParityRoutes 让手机上能用电脑端同一套界面：界面要读的状态只读放行，任务的组织（群和角色、自动化、
// 群聊里对任务说话）可以在手机上做。仍然只能在电脑上做的：改任何设置和密钥、登录和退出、订阅付款、
// 装技能和连接器、装运行时、登记新的工作目录、在电脑上打开文件和网址、删除任务。
func (s *Service) mobileParityRoutes(mux *http.ServeMux) {
	// 只读：账号、首次引导状态、群和角色、自动化、技能和连接器、工作目录、订阅与用量、技能同步状态、执行设备。
	mux.HandleFunc("GET /api/account", s.getAccount)
	mux.HandleFunc("GET /api/settings/onboarding", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.onboarding.Get())
	})
	mux.HandleFunc("GET /api/roles", s.listRoles)
	mux.HandleFunc("GET /api/groups", s.listGroups)
	mux.HandleFunc("GET /api/automations", s.listAutomations)
	mux.HandleFunc("GET /api/skills", s.listSkills)
	mux.HandleFunc("GET /api/skills/{id}", s.getSkill)
	mux.HandleFunc("GET /api/connectors", permissionLocalOnly(s.listConnectors))
	mux.HandleFunc("GET /api/workspaces", s.workspaceList)
	mux.HandleFunc("GET /api/inference/billing", s.inferenceBilling)
	mux.HandleFunc("GET /api/inference/usage", s.inferenceUsage)
	mux.HandleFunc("GET /api/inference/sync", s.skillSyncStatus)
	mux.HandleFunc("GET /api/agent/devices", s.agentDevices)
	// 提示词调试只在电脑上：界面据此不显示那个入口。
	mux.HandleFunc("GET /api/debug", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"debug_prompts": false})
	})
	// 任务的组织：群和角色、自动化、在群聊里对某个任务或成员说话。
	mux.HandleFunc("POST /api/roles", s.saveRole)
	mux.HandleFunc("PUT /api/roles/{id}", s.saveRole)
	mux.HandleFunc("DELETE /api/roles/{id}", s.deleteRole)
	mux.HandleFunc("POST /api/groups", s.createGroup)
	mux.HandleFunc("PATCH /api/groups/{id}", s.updateGroup)
	mux.HandleFunc("DELETE /api/groups/{id}", s.deleteGroup)
	mux.HandleFunc("POST /api/groups/{id}/tasks", s.openGroupTaskDirect)
	mux.HandleFunc("POST /api/tasks/{id}/relay", s.relayGroupMessage)
	mux.HandleFunc("POST /api/automations", s.createAutomation)
	mux.HandleFunc("POST /api/automations/preview", s.previewAutomationSchedule)
	mux.HandleFunc("PUT /api/automations/{id}", s.updateAutomation)
	mux.HandleFunc("DELETE /api/automations/{id}", s.deleteAutomation)
	mux.HandleFunc("POST /api/automations/{id}/run", s.runAutomationNow)
	mux.HandleFunc("POST /api/automations/{id}/enabled", s.setAutomationEnabled)
}

func (s *Service) mobileMoreRoutes(mux *http.ServeMux) {
	s.mobileParityRoutes(mux)
	mux.HandleFunc("POST /api/tasks/{id}/manage", s.mobileManageTask)
	mux.HandleFunc("GET /api/runtimes", s.listRuntimes)
	mux.HandleFunc("GET /api/model-settings", s.getModelSettings)
	mux.HandleFunc("GET /api/model-settings/{runtime}/models", s.getRuntimeModels)
	mux.HandleFunc("GET /api/inference", s.getInference)
	mux.HandleFunc("GET /api/inference/models", s.inferenceModels)
}

func (s *Service) mobileManageTask(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, runner.MaxChatRequestBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var probe struct {
		Action         string `json:"action"`
		PermissionMode string `json:"permission_mode"`
	}
	if json.Unmarshal(data, &probe) != nil || !mobileManageActions[probe.Action] {
		writeError(w, http.StatusForbidden, errors.New("手机访问不支持这个操作，请在电脑上进行"))
		return
	}
	if probe.PermissionMode == "full" {
		writeError(w, http.StatusForbidden, errors.New("「完全访问」权限只能在电脑上打开"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	s.manageTask(w, r)
}
