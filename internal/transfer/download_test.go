package transfer

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func endpointForServer(t *testing.T, serverURL string) PeerEndpoint {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return PeerEndpoint{Address: host, Port: port, Username: "innershare", Password: "password123"}
}

func TestDownloadResumesFromPartialFile(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 64*1024) // 1 MiB
	var rangeStart atomic.Int64
	rangeStart.Store(-1)

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rangeHeader := r.Header.Get("Range")
		if rangeHeader == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		value := strings.TrimPrefix(strings.TrimSpace(rangeHeader), "bytes=")
		value = strings.TrimSuffix(value, "-")
		start, err := strconv.Atoi(value)
		if err != nil || start < 0 || start > len(data) {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		rangeStart.Store(int64(start))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-start))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[start:])
	}))
	defer server.Close()

	manager := NewManager(nil)
	defer manager.Close()
	dir := t.TempDir()
	target := filepath.Join(dir, "大文件.bin")
	offset := 300 * 1024
	if err := os.WriteFile(target+DownloadTempSuffix, data[:offset], 0o600); err != nil {
		t.Fatal(err)
	}

	endpoint := endpointForServer(t, server.URL)
	batchID, taskIDs, err := manager.AddDownloads(endpoint, target, []FileSpec{{
		LocalPath:  target,
		RemotePath: "/大文件.bin",
		Size:       int64(len(data)),
	}})
	if err != nil || batchID == "" || len(taskIDs) != 1 {
		t.Fatalf("添加下载任务失败：%v %s %v", err, batchID, taskIDs)
	}

	if !waitFor(t, 10*time.Second, func() bool { return manager.PendingCount() == 0 }) {
		t.Fatal("下载未完成")
	}
	views := manager.Snapshot()
	if len(views) != 1 || views[0].Status != StatusCompleted {
		t.Fatalf("下载任务状态不正确：%+v", views)
	}
	if rangeStart.Load() != int64(offset) {
		t.Fatalf("应从断点 %d 继续，实际 Range 起点 %d", offset, rangeStart.Load())
	}
	saved, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("下载文件不存在：%v", err)
	}
	if !bytes.Equal(saved, data) {
		t.Fatal("断点续传后的文件内容与原文件不一致")
	}
	if _, err := os.Stat(target + DownloadTempSuffix); !os.IsNotExist(err) {
		t.Fatal("完成后不应残留临时文件")
	}
}

func TestDownloadRetriesAfterNetworkBreak(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 256*1024) // 4 MiB
	var broken atomic.Bool
	broken.Store(true)
	partial := 1024 * 1024

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := 0
		if value := strings.TrimSpace(r.Header.Get("Range")); value != "" {
			value = strings.TrimSuffix(strings.TrimPrefix(value, "bytes="), "-")
			parsed, err := strconv.Atoi(value)
			if err != nil {
				http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
				return
			}
			start = parsed
		}
		if broken.Load() {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			for written := 0; written < partial; written += 64 * 1024 {
				end := written + 64*1024
				if end > partial {
					end = partial
				}
				_, _ = w.Write(data[written:end])
				_ = http.NewResponseController(w).Flush()
			}
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)-start))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[start:])
	}))
	defer server.Close()

	manager := NewManager(nil)
	defer manager.Close()
	dir := t.TempDir()
	target := filepath.Join(dir, "断网.bin")
	endpoint := endpointForServer(t, server.URL)
	if _, _, err := manager.AddDownloads(endpoint, target, []FileSpec{{
		LocalPath: target, RemotePath: "/断网.bin", Size: int64(len(data)),
	}}); err != nil {
		t.Fatal(err)
	}
	var taskID string
	if !waitFor(t, 10*time.Second, func() bool {
		for _, view := range manager.Snapshot() {
			taskID = view.ID
			if view.Status == StatusFailed {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("断网后任务应失败：%+v", manager.Snapshot())
	}
	tempInfo, err := os.Stat(target + DownloadTempSuffix)
	if err != nil || tempInfo.Size() == 0 || tempInfo.Size() >= int64(len(data)) {
		t.Fatalf("失败后应保留部分临时文件：%v %v", tempInfo, err)
	}

	broken.Store(false)
	if !manager.Retry(taskID) {
		t.Fatal("失败任务应可重试")
	}
	if !waitFor(t, 10*time.Second, func() bool {
		for _, view := range manager.Snapshot() {
			if view.ID == taskID {
				return view.Status == StatusCompleted
			}
		}
		return false
	}) {
		t.Fatalf("重试后应完成：%+v", manager.Snapshot())
	}
	saved, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, data) {
		t.Fatal("重试后的文件内容不正确")
	}
	if _, err := os.Stat(target + DownloadTempSuffix); !os.IsNotExist(err) {
		t.Fatal("重试完成后不应残留临时文件")
	}
}

func TestCancelDownloadRemovesTemporaryFile(t *testing.T) {
	const total = 64 << 20
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(total))
		w.WriteHeader(http.StatusOK)
		chunk := make([]byte, 32*1024)
		for {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			time.Sleep(2 * time.Millisecond)
		}
	}))
	defer server.Close()

	manager := NewManager(nil)
	defer manager.Close()
	dir := t.TempDir()
	target := filepath.Join(dir, "取消.bin")
	endpoint := endpointForServer(t, server.URL)
	if _, _, err := manager.AddDownloads(endpoint, target, []FileSpec{{
		LocalPath:  target,
		RemotePath: "/取消.bin",
		Size:       total,
	}}); err != nil {
		t.Fatal(err)
	}

	var taskID string
	if !waitFor(t, 5*time.Second, func() bool {
		for _, view := range manager.Snapshot() {
			if view.Transferred > 0 {
				taskID = view.ID
				return true
			}
		}
		return false
	}) {
		t.Fatal("下载没有开始")
	}
	if !manager.Cancel(taskID) {
		t.Fatal("应能取消下载任务")
	}
	if !waitFor(t, 5*time.Second, func() bool {
		for _, view := range manager.Snapshot() {
			if view.ID == taskID {
				return view.Status == StatusCanceled
			}
		}
		return false
	}) {
		t.Fatalf("任务状态应为已取消：%+v", manager.Snapshot())
	}
	if _, err := os.Stat(target + DownloadTempSuffix); !os.IsNotExist(err) {
		t.Fatal("取消下载后应删除未完成文件")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("取消下载后不应生成目标文件")
	}
}
