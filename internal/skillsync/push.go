package skillsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Remote 是同步的对端：客户端推给调度服务，调度服务推给推理服务器、从推理服务器收回记忆，用的是同一组接口。
type Remote struct {
	URL string
	// Prefix 是接口前缀，默认 SkillsPrefix。
	Prefix string
	Header http.Header
	Client *http.Client
}

func (r Remote) prefix() string {
	if r.Prefix == "" {
		return SkillsPrefix
	}
	return r.Prefix
}

// Blob 读取对端的一份内容，并确认和 sha 一致。
func (r Remote) Blob(ctx context.Context, sha string) ([]byte, error) {
	var data []byte
	if err := r.call(ctx, http.MethodGet, pathBlobs+sha, nil, &data); err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != sha {
		return nil, fmt.Errorf("content %s does not match its sha256", sha[:12])
	}
	return data, nil
}

// Opener 按 SHA-256 读取一份要上传的内容。
type Opener func(sha string) ([]byte, error)

func (r Remote) client() *http.Client {
	if r.Client != nil {
		return r.Client
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

// State 读取接收方当前的清单。
func (r Remote) State(ctx context.Context) (State, error) {
	var state State
	return state, r.call(ctx, http.MethodGet, pathState, nil, &state)
}

// Push 让接收方的清单与 bundles 一致：只上传对方没有的内容，再提交清单。
// check 为 true 时先比对对方的清单摘要，相同就什么都不传。
func (r Remote) Push(ctx context.Context, bundles []Bundle, open Opener, check bool) (State, error) {
	if check {
		state, err := r.State(ctx)
		if err != nil {
			return State{}, err
		}
		if state.Digest != "" && state.Digest == ManifestDigest(bundles) {
			return state, nil
		}
	}
	seen := map[string]bool{}
	shas := []string{}
	for _, b := range bundles {
		for _, f := range b.Files {
			if !seen[f.SHA256] {
				seen[f.SHA256] = true
				shas = append(shas, f.SHA256)
			}
		}
	}
	var plan struct {
		Missing []string `json:"missing"`
	}
	if err := r.call(ctx, http.MethodPost, pathPlan, map[string]any{"blobs": shas}, &plan); err != nil {
		return State{}, err
	}
	for _, sha := range plan.Missing {
		if !seen[sha] {
			continue
		}
		data, err := open(sha)
		if err != nil {
			return State{}, err
		}
		if err = r.call(ctx, http.MethodPut, pathBlobs+sha, data, nil); err != nil {
			return State{}, err
		}
	}
	var state State
	if err := r.call(ctx, http.MethodPost, pathCommit, map[string]any{"bundles": bundles}, &state); err != nil {
		return State{}, err
	}
	return state, nil
}

func (r Remote) call(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	contentType := ""
	switch value := body.(type) {
	case nil:
	case []byte:
		reader, contentType = bytes.NewReader(value), "application/octet-stream"
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		reader, contentType = bytes.NewReader(data), "application/json"
	}
	request, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(r.URL, "/")+r.prefix()+path, reader)
	if err != nil {
		return err
	}
	for key, values := range r.Header {
		request.Header[key] = values
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	response, err := r.client().Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		var failure struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &failure) == nil && failure.Error != "" {
			return &RemoteError{Status: response.StatusCode, Message: failure.Error}
		}
		return &RemoteError{Status: response.StatusCode, Message: strings.TrimSpace(string(data))}
	}
	switch target := out.(type) {
	case nil:
		return nil
	case *[]byte:
		data, err := io.ReadAll(io.LimitReader(response.Body, maxFileSize+1))
		if err == nil && len(data) > maxFileSize {
			err = fmt.Errorf("content larger than %d MiB", maxFileSize>>20)
		}
		*target = data
		return err
	}
	return json.NewDecoder(io.LimitReader(response.Body, maxManifest)).Decode(out)
}

// RemoteError 是接收方拒绝请求时的状态码和说明。
type RemoteError struct {
	Status  int
	Message string
}

func (e *RemoteError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("status %d", e.Status)
	}
	return fmt.Sprintf("status %d: %s", e.Status, e.Message)
}

// IsNotFound 表示接收方没有同步接口（比如旧版本的推理服务）。
func IsNotFound(err error) bool {
	var remote *RemoteError
	return errors.As(err, &remote) && remote.Status == http.StatusNotFound
}
