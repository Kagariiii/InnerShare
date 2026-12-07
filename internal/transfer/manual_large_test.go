package transfer

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// TestManualLargeTransfer 不是常规测试，设置 INNERSHARE_LARGE_TEST=1 后运行，
// 用于验证 2 GB 文件下载/上传时 Go 堆内存没有明显增长。
func TestManualLargeTransfer(t *testing.T) {
	if os.Getenv("INNERSHARE_LARGE_TEST") != "1" {
		t.Skip("设置 INNERSHARE_LARGE_TEST=1 运行 2 GB 传输测试")
	}
	const size = int64(2) << 30

	var received atomic.Int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			count, _ := io.Copy(io.Discard, r.Body)
			received.Store(count)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"large.bin","size":2147483648,"path":"/large.bin"}`))
			return
		}
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(http.StatusOK)
		chunk := make([]byte, 64*1024)
		written := int64(0)
		for written < size {
			n, err := w.Write(chunk)
			if err != nil {
				return
			}
			written += int64(n)
		}
	}))
	defer server.Close()

	manager := NewManager(nil)
	defer manager.Close()
	dir := t.TempDir()
	endpoint := endpointForServer(t, server.URL)

	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	target := filepath.Join(dir, "large.bin")
	if _, _, err := manager.AddDownloads(endpoint, target, []FileSpec{{
		LocalPath: target, RemotePath: "/large.bin", Size: size,
	}}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if !waitFor(t, 5*time.Minute, func() bool { return manager.PendingCount() == 0 }) {
		t.Fatal("大文件下载超时")
	}
	info, err := os.Stat(target)
	if err != nil || info.Size() != size {
		t.Fatalf("下载文件大小不正确：%v %v", info, err)
	}
	t.Logf("下载 2 GB 用时 %s", time.Since(start))

	uploadFile := filepath.Join(dir, "upload.bin")
	file, err := os.Create(uploadFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(size); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, _, err := manager.AddUploads(endpoint, "/", []FileSpec{{
		LocalPath: uploadFile, RemotePath: "/upload.bin", Size: size,
	}}); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if !waitFor(t, 5*time.Minute, func() bool { return manager.PendingCount() == 0 }) {
		t.Fatal("大文件上传超时")
	}
	if received.Load() != size {
		t.Fatalf("服务端收到 %d 字节，应为 %d", received.Load(), size)
	}
	t.Logf("上传 2 GB 用时 %s", time.Since(start))

	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	growth := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("堆内存：前 %.1f MB，后 %.1f MB，增长 %.1f MB", float64(before.HeapAlloc)/1e6, float64(after.HeapAlloc)/1e6, float64(growth)/1e6)
	if growth > 128<<20 {
		t.Fatalf("堆内存增长过大：%d 字节", growth)
	}
}
