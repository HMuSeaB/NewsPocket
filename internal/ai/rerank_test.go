package ai

import "testing"

// Jev Decision Console 上报默认关闭，仅 JEV_CONSOLE_URL 显式设置时启用。
func TestJevConsoleURLFromEnv(t *testing.T) {
	t.Setenv("JEV_CONSOLE_URL", "")
	if got := NewJevReranker(nil).consoleURL; got != "" {
		t.Errorf("未设置 JEV_CONSOLE_URL 时应禁用上报，实际 %q", got)
	}
	t.Setenv("JEV_CONSOLE_URL", "http://localhost:3000/")
	if got := NewJevReranker(nil).consoleURL; got != "http://localhost:3000" {
		t.Errorf("设置后应启用并去掉尾斜杠，实际 %q", got)
	}
}
