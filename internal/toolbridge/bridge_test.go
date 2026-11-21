package toolbridge

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/platform"
)

type rpcResult struct {
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func post(t *testing.T, url string, body string) (int, rpcResult) {
	t.Helper()
	response, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var result rpcResult
	if response.StatusCode == http.StatusOK {
		if err = json.NewDecoder(response.Body).Decode(&result); err != nil {
			t.Fatal(err)
		}
	}
	return response.StatusCode, result
}

// callToolContent 调用工具，返回结果里唯一的一块内容。
func callToolContent(t *testing.T, url, name string, args any) (content, bool) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	status, result := post(t, url, string(raw))
	if status != http.StatusOK || result.Error != nil {
		t.Fatalf("%s: status %d error %+v", name, status, result.Error)
	}
	var payload struct {
		Content []content `json:"content"`
		IsError bool      `json:"isError"`
	}
	if err := json.Unmarshal(result.Result, &payload); err != nil || len(payload.Content) != 1 {
		t.Fatalf("%s: bad payload %s", name, result.Result)
	}
	return payload.Content[0], payload.IsError
}

func callTool(t *testing.T, url, name string, args any) (string, bool) {
	t.Helper()
	block, failed := callToolContent(t, url, name, args)
	if block.Type != "text" {
		t.Fatalf("%s: expected text content, got %s", name, block.Type)
	}
	return block.Text, failed
}

// pngHeader 构造只有文件头的 PNG：image.DecodeConfig 读到 IHDR 就返回尺寸，用来测试尺寸上限。
func pngHeader(width, height int) []byte {
	data := make([]byte, 13)
	binary.BigEndian.PutUint32(data[0:], uint32(width))
	binary.BigEndian.PutUint32(data[4:], uint32(height))
	data[8], data[9] = 8, 2 // 8 位 RGB
	chunk := append([]byte("IHDR"), data...)
	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	_ = binary.Write(&out, binary.BigEndian, uint32(len(data)))
	out.Write(chunk)
	_ = binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return out.Bytes()
}

func TestBridgeTools(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bridge := New()
	mux := http.NewServeMux()
	mux.Handle("/api/mcp/{token}", bridge)
	server := httptest.NewServer(mux)
	defer server.Close()
	token, release := bridge.Open(&Session{Exec: executor.Local{}, Root: root, Shell: platform.POSIXShell()})
	url := server.URL + "/api/mcp/" + token

	status, result := post(t, url, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	if status != 200 || !bytes.Contains(result.Result, []byte(`"protocolVersion":"2025-06-18"`)) {
		t.Fatalf("initialize %d %s", status, result.Result)
	}
	if status, _ = post(t, url, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Fatalf("notification status %d", status)
	}
	_, result = post(t, url, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	for _, name := range []string{"Read", "Write", "Edit", "Bash", "Glob", "Grep"} {
		if !bytes.Contains(result.Result, []byte(`"name":"`+name+`"`)) {
			t.Fatalf("tools/list missing %s", name)
		}
	}

	if text, failed := callTool(t, url, "Write", map[string]string{"file_path": "src/app.txt", "content": "alpha\nbeta\nbeta\n"}); failed || !strings.Contains(text, "已写入") {
		t.Fatalf("write: %s", text)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "src", "app.txt")); string(data) != "alpha\nbeta\nbeta\n" {
		t.Fatalf("written content %q", data)
	}
	if text, failed := callTool(t, url, "Read", map[string]any{"file_path": filepath.Join(root, "src/app.txt"), "offset": 2, "limit": 1}); failed || !strings.HasPrefix(text, "     2\tbeta\n") || !strings.Contains(text, "共 3 行") {
		t.Fatalf("read: %q", text)
	}
	if text, failed := callTool(t, url, "Edit", map[string]any{"file_path": "src/app.txt", "old_string": "beta", "new_string": "gamma"}); !failed || !strings.Contains(text, "2 次") {
		t.Fatalf("ambiguous edit should fail: %s", text)
	}
	if text, failed := callTool(t, url, "Edit", map[string]any{"file_path": "src/app.txt", "old_string": "beta", "new_string": "gamma", "replace_all": true}); failed {
		t.Fatalf("edit: %s", text)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "src", "app.txt")); string(data) != "alpha\ngamma\ngamma\n" {
		t.Fatalf("edited content %q", data)
	}
	if runtime.GOOS != "windows" {
		if text, failed := callTool(t, url, "Bash", map[string]string{"command": "pwd && cd src && ls"}); failed || text != root+"\napp.txt\n" {
			t.Fatalf("bash: %q", text)
		}
		if text, failed := callTool(t, url, "Bash", map[string]string{"command": "echo bad >&2; exit 4"}); !failed || !strings.Contains(text, "bad") || !strings.Contains(text, "退出码 4") {
			t.Fatalf("failing bash: %q", text)
		}
	}
	if text, failed := callTool(t, url, "Glob", map[string]string{"pattern": "**/*.txt"}); failed || text != filepath.Join(root, "src", "app.txt") {
		t.Fatalf("glob: %q", text)
	}
	if text, failed := callTool(t, url, "Grep", map[string]any{"pattern": "GAMMA", "-i": true}); failed || !strings.HasSuffix(text, "app.txt:2:gamma\n"+filepath.Join(root, "src", "app.txt")+":3:gamma") {
		t.Fatalf("grep: %q", text)
	}
	if text, failed := callTool(t, url, "Read", map[string]string{"file_path": "missing.txt"}); !failed || !strings.Contains(text, "文件不存在") {
		t.Fatalf("missing read: %q", text)
	}
	// 图片作为图片内容交给模型看（Agent 验收界面时读截图）；其他二进制仍然拒绝；过大的图片提示先缩小。
	var shot bytes.Buffer
	if err := png.Encode(&shot, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"shot.png": shot.Bytes(), "huge.png": pngHeader(9000, 10), "blob.bin": {0, 1, 2, 3}} {
		if err := os.WriteFile(filepath.Join(root, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if block, failed := callToolContent(t, url, "Read", map[string]string{"file_path": "shot.png"}); failed || block.Type != "image" || block.MimeType != "image/png" || block.Data != base64.StdEncoding.EncodeToString(shot.Bytes()) {
		t.Fatalf("image read: failed=%v type=%s mime=%s", failed, block.Type, block.MimeType)
	}
	if text, failed := callTool(t, url, "Read", map[string]string{"file_path": "huge.png"}); !failed || !strings.Contains(text, "9000×10") || !strings.Contains(text, "先缩小") {
		t.Fatalf("huge image read: %q", text)
	}
	if text, failed := callTool(t, url, "Read", map[string]string{"file_path": "blob.bin"}); !failed || !strings.Contains(text, "二进制") {
		t.Fatalf("binary read: %q", text)
	}
	// 免确认的只读工具不能读工作目录之外，包括借 .. 跳出去。
	outside := filepath.Dir(root)
	for name, args := range map[string]map[string]string{
		"Read": {"file_path": "../secret.txt"},
		"Glob": {"pattern": filepath.Join(outside, "*")},
		"Grep": {"pattern": "x", "path": outside},
	} {
		if text, failed := callTool(t, url, name, args); !failed || !strings.Contains(text, "只能读取任务工作目录") {
			t.Fatalf("%s outside workspace should be refused: %q", name, text)
		}
	}

	release()
	if status, _ = post(t, url, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`); status != http.StatusNotFound {
		t.Fatalf("released session still answers: %d", status)
	}
}
