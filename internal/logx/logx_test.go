package logx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoggerWritesAndSanitizes(t *testing.T) {
	dir := t.TempDir()
	logger, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	logger.Infof("登录成功，用户名 %s", "alice")
	logger.Warnf("password=hunter2 尝试登录")
	logger.Errorf(`{"username":"bob","passwordBcrypt":"$2a$10$secret-hash"}`)
	logger.Infof("Authorization: Basic YWxpY2U6aHVudGVyMg==")

	data, err := os.ReadFile(filepath.Join(dir, logFileName))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, forbidden := range []string{"hunter2", "secret-hash", "YWxpY2U6aHVudGVyMg=="} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("日志中出现敏感内容 %q:\n%s", forbidden, text)
		}
	}
	if !strings.Contains(text, "登录成功") {
		t.Fatalf("日志缺少普通内容:\n%s", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("日志缺少脱敏占位符:\n%s", text)
	}
}

func TestSanitizeVariants(t *testing.T) {
	cases := map[string]string{
		"password=abc123":                   "password=***",
		"密码: 中文密码":                          "密码: ***",
		`"webdavDigestHA1":"deadbeef"`:      `"webdavDigestHA1":"***"`,
		"Authorization: Bearer token-value": "Authorization: ***",
	}
	for input, want := range cases {
		if got := Sanitize(input); got != want {
			t.Fatalf("Sanitize(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestRotationKeepsLimitedFiles(t *testing.T) {
	dir := t.TempDir()
	logger, err := NewWithOptions(dir, Options{MaxBytes: 300, MaxFiles: 3})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 200; i++ {
		logger.Infof("第 %d 条测试日志，内容足够长以触发轮转。", i)
	}
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var logs []os.DirEntry
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".log") {
			logs = append(logs, entry)
		}
	}
	if len(logs) > 3 {
		t.Fatalf("日志文件数量 = %d, want <= 3", len(logs))
	}
	for _, entry := range logs {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		// 轮转是写入前判断，单条日志会略微超过阈值，但不应该接近两倍。
		if info.Size() > 600 {
			t.Fatalf("%s 大小 = %d, 轮转未生效", entry.Name(), info.Size())
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s 权限 = %o, want 600", entry.Name(), info.Mode().Perm())
		}
	}
}
