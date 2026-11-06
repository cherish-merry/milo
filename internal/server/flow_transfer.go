package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/runner"
)

// flowDocumentKind 标记可移植的 Flow 文件；导入时据此识别导出文档。
const flowDocumentKind = "milo.flow/v1"
const flowDocumentLimit = 4 << 20

// flowDocument 是导出文件的内容：注册表来源始终剥离，导入后由本地库重新编号。
type flowDocument struct {
	Kind       string        `json:"kind"`
	ExportedAt string        `json:"exported_at"`
	Flow       flow.FlowSpec `json:"flow"`
}

func (s *Service) registerFlowTransfer(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/flows/new", s.newFlow)
	mux.HandleFunc("POST /api/flows/import", s.importFlow)
	mux.HandleFunc("GET /api/flows/{id}/export", s.exportFlow)
}

// newFlow 创建一个空白 Flow：还没有环节，由编辑器补充环节和连线。
func (s *Service) newFlow(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, errors.New("flow name is required"))
		return
	}
	zh := runner.ResolveLocale(r.Header.Get("Accept-Language")) == "zh-CN"
	summary := strings.TrimSpace(input.Description)
	if summary == "" {
		summary = text(zh, "新建的流程，补充流程说明后即可使用。", "A new flow. Add a description before using it.")
	}
	spec := flow.FlowSpec{APIVersion: flow.APIVersion, Revision: 1, Name: name, Summary: summary, Objective: summary, Steps: []flow.Step{}}
	s.saveReceivedFlow(w, spec, name)
}

// importFlow 把导出文档、FlowHub 包或裸 Flow 定义收录为新的本地 Flow。
func (s *Service) importFlow(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, flowDocumentLimit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(data) > flowDocumentLimit {
		writeError(w, http.StatusRequestEntityTooLarge, errors.New("flow document exceeds 4 MiB"))
		return
	}
	spec, err := decodeFlowDocument(data)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if spec.APIVersion != "" && spec.APIVersion != flow.APIVersion {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unsupported flow API version %q", spec.APIVersion))
		return
	}
	spec.APIVersion = flow.APIVersion
	// 导入的副本是本地新 Flow，注册表来源与发布身份不随文件转移。
	spec.Source = nil
	spec.Revision = 1
	s.saveReceivedFlow(w, spec, spec.Name)
}

// saveReceivedFlow 为新 Flow 选定本地未占用的标识与名称后写入目录。
func (s *Service) saveReceivedFlow(w http.ResponseWriter, spec flow.FlowSpec, name string) {
	flows, err := s.Store.ListFlows()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// 早期“交付物 / 检查”格式先转成环节，存档与返回给界面的内容一致。
	spec = spec.Normalized()
	spec.ID, spec.Name = unusedFlowIdentity(flows, spec.ID, name)
	if err = s.Store.SaveFlow(spec); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, flow.ErrFlowRevisionConflict) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"flow": projectFlow(spec)})
}

// exportFlow 返回可再次导入的 Flow 文件，默认导出最新版本。
func (s *Service) exportFlow(w http.ResponseWriter, r *http.Request) {
	spec, err := s.requestedFlow(r)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	spec.Source = nil
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", flowDocumentName(spec)))
	writeJSON(w, http.StatusOK, flowDocument{Kind: flowDocumentKind, ExportedAt: s.Now().UTC().Format(time.RFC3339), Flow: spec})
}

func decodeFlowDocument(data []byte) (flow.FlowSpec, error) {
	// 导出文档与 FlowHub 包都把定义放在 flow 字段下，各自的信封字段仅作标注。
	var envelope struct {
		Kind       string         `json:"kind,omitempty"`
		ExportedAt string         `json:"exported_at,omitempty"`
		Namespace  string         `json:"namespace,omitempty"`
		Name       string         `json:"name,omitempty"`
		Version    string         `json:"version,omitempty"`
		Visibility string         `json:"visibility,omitempty"`
		Digest     string         `json:"digest,omitempty"`
		Flow       *flow.FlowSpec `json:"flow,omitempty"`
	}
	if err := decodeFlowJSON(data, &envelope); err == nil && envelope.Flow != nil {
		return *envelope.Flow, nil
	}
	var spec flow.FlowSpec
	if err := decodeFlowJSON(data, &spec); err != nil {
		return flow.FlowSpec{}, fmt.Errorf("unrecognized flow document: %w", err)
	}
	return spec, nil
}

func decodeFlowJSON(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("document must contain one JSON value")
	}
	return nil
}

// unusedFlowIdentity 避开已占用的标识和名称：目录按名称归并，重名的 Flow 会彼此遮蔽。
func unusedFlowIdentity(flows []flow.FlowSpec, id, name string) (string, string) {
	ids, names := map[string]bool{}, map[string]bool{}
	for _, flow := range flows {
		ids[flow.ID] = true
		names[strings.TrimSpace(flow.Name)] = true
	}
	name = strings.TrimSpace(name)
	base := flowSlug(id)
	if base == "" {
		base = flowSlug(name)
	}
	if base == "" {
		base = "flow"
	}
	nextID, nextName := base, name
	for suffix := 2; ids[nextID]; suffix++ {
		nextID = fmt.Sprintf("%s-%d", base, suffix)
	}
	for suffix := 2; names[nextName]; suffix++ {
		nextName = fmt.Sprintf("%s (%d)", name, suffix)
	}
	return nextID, nextName
}

func flowDocumentName(spec flow.FlowSpec) string {
	base := flowSlug(spec.ID)
	if base == "" {
		base = flowSlug(spec.Name)
	}
	if base == "" {
		base = "flow"
	}
	return fmt.Sprintf("%s-r%d.flow.json", base, spec.Revision)
}

var flowSlugSeparator = regexp.MustCompile(`[^a-z0-9._-]+`)

func flowSlug(value string) string {
	slug := strings.Trim(flowSlugSeparator.ReplaceAllString(strings.ToLower(strings.TrimSpace(value)), "-"), "-._")
	if len(slug) > 48 {
		slug = strings.TrimRight(slug[:48], "-._")
	}
	return slug
}

func text(zh bool, chinese, english string) string {
	if zh {
		return chinese
	}
	return english
}
