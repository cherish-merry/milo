package server

import (
	"os"
	"testing"
)

// 测试默认不连官方 Milo Cloud：需要推理服务的测试各自指向本地的假服务（见 newAccountHarness）。
func TestMain(m *testing.M) {
	builtinServerURL = ""
	os.Exit(m.Run())
}
