package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"com.innershare.app/internal/config"
	"com.innershare.app/internal/discovery"
)

func connectTestPeer(t *testing.T) (*Service, *config.Store, remotePeer) {
	t.Helper()
	remote := startRemotePeer(t)
	service, store, _ := newPeerService(t, discovery.ManualPeer{
		Address: "127.0.0.1", Port: remote.port, DeviceID: "remote-device",
		Name: "远端设备", OS: "mac", Fingerprint: remote.fingerprint,
	})
	result := service.ConnectPeer(ConnectPeerInput{PeerID: "remote-device", Password: "password123"})
	if !result.OK {
		t.Fatalf("连接测试设备失败：%+v", result)
	}
	return service, store, remote
}

func waitTransfers(t *testing.T, service *Service) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if service.PendingTransfers() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("传输在 10 秒内没有完成，剩余 %d", service.PendingTransfers())
}

func TestInspectUploadDetectsConflictsAndInvalidNames(t *testing.T) {
	service, _, _ := connectTestPeer(t)

	localDir := t.TempDir()
	conflictPath := filepath.Join(localDir, "说明.txt")
	if err := os.WriteFile(conflictPath, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(localDir, "资料")
	if err := os.MkdirAll(filepath.Join(folder, "子目录"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "子目录", "a.txt"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}

	inspection := service.InspectUpload(UploadInspectInput{
		PeerID:     "remote-device",
		RemoteDir:  "/",
		LocalPaths: []string{conflictPath, folder},
	})
	if !inspection.OK {
		t.Fatalf("检查上传失败：%+v", inspection)
	}
	if len(inspection.Items) != 2 {
		t.Fatalf("应返回 2 个项目：%+v", inspection.Items)
	}
	byName := map[string]UploadItemInspect{}
	for _, item := range inspection.Items {
		byName[item.Name] = item
	}
	if !byName["说明.txt"].Exists {
		t.Fatal("同名文件应被标记为已存在")
	}
	folderItem, ok := byName["资料"]
	if !ok || !folderItem.IsDir {
		t.Fatalf("文件夹项目不正确：%+v", folderItem)
	}
	if len(folderItem.Dirs) != 2 || folderItem.Dirs[0] != "/资料" {
		t.Fatalf("文件夹目录列表不正确：%+v", folderItem.Dirs)
	}
	if len(folderItem.Files) != 1 || folderItem.Files[0].RelativePath != "子目录/a.txt" {
		t.Fatalf("文件夹文件列表不正确：%+v", folderItem.Files)
	}
}

func TestStartUploadAndDownload(t *testing.T) {
	service, store, _ := connectTestPeer(t)

	downloadDir := t.TempDir()
	if err := store.Update(func(cfg *config.Config) error {
		cfg.DownloadDir = downloadDir
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	localDir := t.TempDir()
	uploadFile := filepath.Join(localDir, "上传.txt")
	if err := os.WriteFile(uploadFile, []byte("上传内容"), 0o600); err != nil {
		t.Fatal(err)
	}

	start := service.StartUpload(StartUploadInput{
		PeerID:    "remote-device",
		RemoteDir: "/",
		Files: []StartUploadFile{{
			LocalPath:  uploadFile,
			RemotePath: "/上传.txt",
			Conflict:   "fail",
		}},
	})
	if !start.OK || start.BatchID == "" {
		t.Fatalf("开始上传失败：%+v", start)
	}
	waitTransfers(t, service)
	for _, task := range service.GetTransfers() {
		if task.Status != "completed" {
			t.Fatalf("上传任务未完成：%+v", task)
		}
	}
	list := service.ListPeerDir(ListPeerDirInput{PeerID: "remote-device", Path: "/"})
	found := false
	for _, entry := range list.Entries {
		if entry.Name == "上传.txt" && entry.SizeBytes == int64(len("上传内容")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("远程目录中未找到上传文件：%+v", list.Entries)
	}

	download := service.StartDownload(StartDownloadInput{
		PeerID: "remote-device",
		Items:  []DownloadItemInput{{Path: "/说明.txt", Name: "说明.txt", Size: 5}},
	})
	if !download.OK || download.BatchID == "" {
		t.Fatalf("开始下载失败：%+v", download)
	}
	waitTransfers(t, service)
	for _, task := range service.GetTransfers() {
		if task.Status == "failed" {
			t.Fatalf("下载任务失败：%+v", task)
		}
	}
	data, err := os.ReadFile(filepath.Join(downloadDir, "说明.txt"))
	if err != nil {
		t.Fatalf("下载文件不存在：%v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("下载内容不正确：%q", string(data))
	}
	if _, err := os.Stat(filepath.Join(downloadDir, "说明.txt.innershare-download")); !os.IsNotExist(err) {
		t.Fatal("完成后不应残留下载临时文件")
	}

	// 再次下载同名文件应自动改名为“说明 (1).txt”。
	downloadAgain := service.StartDownload(StartDownloadInput{
		PeerID: "remote-device",
		Items:  []DownloadItemInput{{Path: "/说明.txt", Name: "说明.txt", Size: 5}},
	})
	if !downloadAgain.OK {
		t.Fatalf("再次下载失败：%+v", downloadAgain)
	}
	waitTransfers(t, service)
	if _, err := os.Stat(filepath.Join(downloadDir, "说明 (1).txt")); err != nil {
		t.Fatalf("同名下载应自动改名：%v", err)
	}
}

func TestRemoteFileOperations(t *testing.T) {
	service, _, _ := connectTestPeer(t)

	if result := service.CreateFolder(CreateFolderInput{PeerID: "remote-device", Parent: "/", Name: "新建"}); !result.OK {
		t.Fatalf("新建文件夹失败：%+v", result)
	}
	if result := service.CreateFolder(CreateFolderInput{PeerID: "remote-device", Parent: "/", Name: "a:b"}); result.OK {
		t.Fatal("非法名称应被拒绝")
	} else if result.Code != "INVALID_NAME" {
		t.Fatalf("非法名称错误码不正确：%+v", result)
	}

	if result := service.RenamePeerItem(RenamePeerItemInput{PeerID: "remote-device", Path: "/新建", NewName: "改名"}); !result.OK {
		t.Fatalf("重命名失败：%+v", result)
	}
	if result := service.RenamePeerItem(RenamePeerItemInput{PeerID: "remote-device", Path: "/改名", NewName: "说明.txt"}); result.OK {
		t.Fatal("重命名到已存在名称应失败")
	}

	if result := service.DeletePeerItems(DeletePeerItemsInput{PeerID: "remote-device", Paths: []string{"/改名", "/说明.txt"}}); !result.OK {
		t.Fatalf("删除失败：%+v", result)
	}
	list := service.ListPeerDir(ListPeerDirInput{PeerID: "remote-device", Path: "/"})
	for _, entry := range list.Entries {
		if entry.Name == "改名" || entry.Name == "说明.txt" {
			t.Fatalf("删除后仍存在：%s", entry.Name)
		}
	}
	if result := service.DeletePeerItems(DeletePeerItemsInput{PeerID: "remote-device", Paths: []string{"/"}}); result.OK {
		t.Fatal("不应允许删除共享根目录")
	}
}
