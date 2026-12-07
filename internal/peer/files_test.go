package peer_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"
)

func TestClientFileOperations(t *testing.T) {
	env := newTestEnvironment(t)
	client := peer.NewClient("127.0.0.1", env.port, "innershare", "password123", env.certificate.Fingerprint())
	defer client.Close()
	ctx := context.Background()

	content := strings.Repeat("0123456789", 2000)
	result, err := client.Upload(ctx, "/报告.txt", strings.NewReader(content), int64(len(content)), fsguard.ConflictFail)
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}
	if result.Name != "报告.txt" || result.Size != int64(len(content)) {
		t.Fatalf("上传结果不正确: %+v", result)
	}
	saved, err := os.ReadFile(filepath.Join(env.root, "报告.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != content {
		t.Fatal("服务端文件内容与上传内容不一致")
	}

	stream, err := client.Download(ctx, "/报告.txt", 100)
	if err != nil {
		t.Fatalf("断点下载失败: %v", err)
	}
	if !stream.Resumed || stream.Start != 100 || stream.Total != int64(len(content)) {
		t.Fatalf("Range 响应不正确: start=%d total=%d resumed=%v", stream.Start, stream.Total, stream.Resumed)
	}
	partial, err := io.ReadAll(stream.Body)
	if err != nil {
		t.Fatal(err)
	}
	stream.Close()
	if string(partial) != content[100:] {
		t.Fatal("断点下载内容不正确")
	}

	full, err := client.Download(ctx, "/报告.txt", 0)
	if err != nil {
		t.Fatal(err)
	}
	all, err := io.ReadAll(full.Body)
	if err != nil {
		t.Fatal(err)
	}
	full.Close()
	if string(all) != content || full.Resumed {
		t.Fatal("完整下载内容不正确")
	}

	if err := client.Mkdir(ctx, "/资料"); err != nil {
		t.Fatalf("新建文件夹失败: %v", err)
	}
	if info, err := os.Stat(filepath.Join(env.root, "资料")); err != nil || !info.IsDir() {
		t.Fatalf("远程文件夹未创建: %v", err)
	}

	if err := client.Rename(ctx, "/报告.txt", "说明.txt"); err != nil {
		t.Fatalf("重命名失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.root, "说明.txt")); err != nil {
		t.Fatal("重命名后的文件不存在")
	}

	if err := client.Delete(ctx, []string{"/说明.txt", "/资料"}); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.root, "说明.txt")); !os.IsNotExist(err) {
		t.Fatal("文件未被删除")
	}
	if _, err := os.Stat(filepath.Join(env.root, "资料")); !os.IsNotExist(err) {
		t.Fatal("文件夹未被删除")
	}
}

func TestClientUploadConflictRename(t *testing.T) {
	env := newTestEnvironment(t)
	client := peer.NewClient("127.0.0.1", env.port, "innershare", "password123", env.certificate.Fingerprint())
	defer client.Close()
	ctx := context.Background()

	if _, err := client.Upload(ctx, "/同名.txt", strings.NewReader("first"), 5, fsguard.ConflictFail); err != nil {
		t.Fatal(err)
	}
	result, err := client.Upload(ctx, "/同名.txt", strings.NewReader("second"), 6, fsguard.ConflictRename)
	if err != nil {
		t.Fatalf("保留两者上传失败: %v", err)
	}
	if result.Name != "同名 (1).txt" {
		t.Fatalf("应生成 同名 (1).txt，实际：%s", result.Name)
	}
	data, err := os.ReadFile(filepath.Join(env.root, "同名 (1).txt"))
	if err != nil || string(data) != "second" {
		t.Fatalf("重命名后的上传内容不正确: %v", err)
	}
}

func TestClientRejectsInvalidName(t *testing.T) {
	env := newTestEnvironment(t)
	client := peer.NewClient("127.0.0.1", env.port, "innershare", "password123", env.certificate.Fingerprint())
	defer client.Close()

	err := client.Mkdir(context.Background(), "/a:b")
	if err == nil {
		t.Fatal("非法文件名应被拒绝")
	}
	if !peer.IsRemoteCode(err, fsguard.CodeInvalidName) {
		t.Fatalf("应返回 INVALID_NAME，实际：%v", err)
	}
	if !strings.Contains(err.Error(), "名称不能包含") {
		t.Fatalf("错误说明应来自服务端：%v", err)
	}
}

type blockingReader struct {
	ctx  context.Context
	sent int
}

func (r *blockingReader) Read(p []byte) (int, error) {
	if r.sent < 1024 {
		n := len(p)
		if n > 1024-r.sent {
			n = 1024 - r.sent
		}
		for index := 0; index < n; index++ {
			p[index] = 'x'
		}
		r.sent += n
		return n, nil
	}
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func TestClientUploadCancelRemovesPartFile(t *testing.T) {
	env := newTestEnvironment(t)
	client := peer.NewClient("127.0.0.1", env.port, "innershare", "password123", env.certificate.Fingerprint())
	defer client.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := client.Upload(ctx, "/中断.bin", &blockingReader{ctx: ctx}, 100<<20, fsguard.ConflictFail)
		done <- err
	}()

	// 等待服务端创建上传临时文件。
	hasPart := func() bool {
		matches, _ := filepath.Glob(filepath.Join(env.root, ".innershare-upload-*.part"))
		return len(matches) > 0
	}
	deadline := time.Now().Add(5 * time.Second)
	for !hasPart() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !hasPart() {
		cancel()
		t.Fatal("服务端未创建上传临时文件")
	}

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("取消上传应返回错误")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消上传后请求未结束")
	}
	deadline = time.Now().Add(5 * time.Second)
	for hasPart() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if hasPart() {
		t.Fatal("取消上传后服务端应删除 .part 临时文件")
	}
	if _, err := os.Stat(filepath.Join(env.root, "中断.bin")); !os.IsNotExist(err) {
		t.Fatal("取消上传不应生成目标文件")
	}
}
