package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/mobilelink"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 手机 App 的系统通知：任务做完、出错、或者在等用户回答 / 批准时，给已配对并登记了通知地址的手机发一条通知。
//
//   - 手机经加密通道把自己的通知地址交给电脑（POST /api/mobile/push），电脑记在这台手机名下。
//   - 电脑盯着任务变化，发现该通知时请 Milo Cloud 代发（POST /api/mobile/push/send）：苹果和谷歌的推送凭据
//     在云端，不发给每台电脑。所以通知和中转一样，需要登录 Milo Cloud 且订阅有效；只用同网直连、没登录的
//     用户收不到系统通知。
//   - 通知里只有任务的名字和「做完了 / 出错了 / 在等你」，不带对话内容。

const (
	mobilePushRegisterPath = "/api/mobile/push"
	mobilePushSendPath     = "/api/mobile/push/send"

	pushDone    = "done"
	pushError   = "error"
	pushWaiting = "waiting"
)

// mobileAppHandler 是手机 App 加密通道里的接口：白名单之外多一个登记通知地址的入口（要知道是哪台手机，
// 所以只在 App 的通道里有，手机网页没有）。
func (s *Service) mobileAppHandler() http.Handler {
	api := s.mobileHandler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != mobilePushRegisterPath {
			api.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
			return
		}
		var input struct {
			Token    string `json:"token"`
			Platform string `json:"platform"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		store, err := s.mobileDirect().links()
		if err == nil {
			err = store.SetPush(r.Header.Get(mobilelink.DeviceHeader), strings.TrimSpace(input.Token), input.Platform)
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// pushNote 是一条要发的通知。
type pushNote struct {
	Category string `json:"category"`
	TaskID   string `json:"task_id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
}

type taskPushState struct {
	active  bool
	waiting int
}

// mobilePusher 盯着任务变化，决定什么时候发通知。
type mobilePusher struct {
	service *Service
	mu      sync.Mutex
	seen    map[string]taskPushState
	// send 把通知发出去，测试里换成记录。
	send func(context.Context, pushNote, []mobilelink.PushTarget) error
}

func (s *Service) mobilePusher() *mobilePusher {
	s.mobilePushOnce.Do(func() {
		s.mobilePushState = &mobilePusher{service: s, seen: map[string]taskPushState{}}
		s.mobilePushState.send = s.mobilePushState.sendViaCloud
	})
	return s.mobilePushState
}

// run 订阅任务变化，直到 ctx 结束。
func (p *mobilePusher) run(ctx context.Context) {
	hub := p.service.changeHubState()
	sub := hub.subscribe()
	defer hub.unsubscribe(sub)
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.wake:
		}
		keys, _, _ := sub.take()
		for _, key := range keys {
			if _, id, found := strings.Cut(key, "\x00"); found {
				p.observe(ctx, id)
			}
		}
	}
}

// observe 看一个任务现在的样子，和上次比：从执行中变成停下 → 做完或出错；等用户的事从没有变成有 → 在等你。
// 第一次看到一个任务只记下状态，不发通知（Milo 刚启动时不把旧任务都通知一遍）。
func (p *mobilePusher) observe(ctx context.Context, id string) {
	s := p.service
	t, err := s.Store.LoadTask(id)
	if err != nil {
		return
	}
	now := taskPushState{active: s.taskActive(id), waiting: s.questionState().attention(id)}
	if s.permissions != nil {
		now.waiting += len(s.permissions.list(id))
	}
	p.mu.Lock()
	before, known := p.seen[id]
	p.seen[id] = now
	p.mu.Unlock()
	if !known {
		return
	}
	category := ""
	switch {
	case now.waiting > 0 && before.waiting == 0:
		category = pushWaiting
	case before.active && !now.active && now.waiting == 0:
		category = pushDone
		if t.Status == "failed" || t.Status == "interrupted" {
			category = pushError
		}
	}
	if category == "" {
		return
	}
	store, err := s.mobileDirect().links()
	if err != nil {
		return
	}
	targets := store.PushTargets()
	if len(targets) == 0 {
		return
	}
	title := firstTaskLine(t)
	body := map[string]string{pushDone: "做完了", pushError: "停下了，需要你看一下", pushWaiting: "在等你回复"}[category]
	go func() {
		sendCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = p.send(sendCtx, pushNote{Category: category, TaskID: id, Title: title, Body: body}, targets)
	}()
	_ = ctx
}

func firstTaskLine(t *task.Task) string {
	name := t.Name
	if strings.TrimSpace(name) == "" {
		name = t.Goal
	}
	for _, line := range strings.Split(name, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return clipRunes(line, 60)
		}
	}
	return "Milo"
}

// sendViaCloud 请 Milo Cloud 代发；没登录时什么都不做。
func (p *mobilePusher) sendViaCloud(ctx context.Context, note pushNote, targets []mobilelink.PushTarget) error {
	service, err := (runner.ModelSettingsStore{Root: p.service.DataDir}).LoadInferenceService()
	if err != nil || service.URL == "" || service.Token == "" {
		return errors.New("not signed in to Milo Cloud")
	}
	payload, _ := json.Marshal(map[string]any{"targets": targets, "category": note.Category, "task_id": note.TaskID, "title": note.Title, "body": note.Body})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, service.URL+mobilePushSendPath, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+service.Token)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return errors.New("Milo Cloud did not accept the notification: " + response.Status)
	}
	return nil
}
