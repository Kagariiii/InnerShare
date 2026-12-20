package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"com.innershare.app/internal/discovery"
	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/peer"
	"com.innershare.app/internal/transfer"
)

const (
	// metadataTimeout 是目录列表、新建、重命名、删除等非流式操作的超时时间。
	metadataTimeout = 15 * time.Second
	// maxDownloadDepth 防止异常符号链接导致下载递归过深。
	maxDownloadDepth = 96
)

// TransferTaskView 是传输任务的界面快照，字段直接来自 internal/transfer。
type TransferTaskView = transfer.TaskView

// TransferBatchResult 是一批传输结束后的通知。
type TransferBatchResult = transfer.BatchResult

// UploadInspectInput 是检查上传目标是否重名的参数。
type UploadInspectInput struct {
	PeerID     string   `json:"peerId"`
	RemoteDir  string   `json:"remoteDir"`
	LocalPaths []string `json:"localPaths"`
}

// UploadFileInspect 是文件夹中一个待上传文件的检查结果。
type UploadFileInspect struct {
	LocalPath    string `json:"localPath"`
	RelativePath string `json:"relativePath"`
	RemotePath   string `json:"remotePath"`
	Size         int64  `json:"size"`
	Exists       bool   `json:"exists"`
}

// UploadItemInspect 是一个待上传的顶层文件或文件夹。
type UploadItemInspect struct {
	LocalPath     string              `json:"localPath"`
	Name          string              `json:"name"`
	SuggestedName string              `json:"suggestedName"`
	RemotePath    string              `json:"remotePath"`
	IsDir         bool                `json:"isDir"`
	Size          int64               `json:"size"`
	Exists        bool                `json:"exists"`
	Dirs          []string            `json:"dirs"`
	Files         []UploadFileInspect `json:"files"`
}

// InvalidUploadName 是被文件名规则拒绝的项目。
type InvalidUploadName struct {
	LocalPath string `json:"localPath"`
	Name      string `json:"name"`
	Message   string `json:"message"`
}

// UploadInspectView 是上传前检查的结果。
type UploadInspectView struct {
	OK                 bool                `json:"ok"`
	Code               string              `json:"code,omitempty"`
	Message            string              `json:"message,omitempty"`
	NeedsPassword      bool                `json:"needsPassword,omitempty"`
	CertificateChanged bool                `json:"certificateChanged,omitempty"`
	Fingerprint        string              `json:"fingerprint,omitempty"`
	Items              []UploadItemInspect `json:"items"`
	Invalid            []InvalidUploadName `json:"invalid"`
}

// StartUploadFile 是前端确认冲突后提交的一个文件上传项。
type StartUploadFile struct {
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	Conflict   string `json:"conflict"`
}

// StartUploadInput 是开始上传的参数。Dirs 会先逐级创建，然后才开始上传文件。
type StartUploadInput struct {
	PeerID    string            `json:"peerId"`
	RemoteDir string            `json:"remoteDir"`
	Dirs      []string          `json:"dirs"`
	Files     []StartUploadFile `json:"files"`
}

// DownloadItemInput 是从浏览器中选择的一个远程项目。
type DownloadItemInput struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	IsDir bool   `json:"isDir"`
	Size  int64  `json:"size"`
}

// StartDownloadInput 是开始下载的参数。
type StartDownloadInput struct {
	PeerID string              `json:"peerId"`
	Items  []DownloadItemInput `json:"items"`
}

// TransferStartView 是开始一批传输的结果。
type TransferStartView struct {
	OK                 bool     `json:"ok"`
	Code               string   `json:"code,omitempty"`
	Message            string   `json:"message,omitempty"`
	NeedsPassword      bool     `json:"needsPassword,omitempty"`
	CertificateChanged bool     `json:"certificateChanged,omitempty"`
	Fingerprint        string   `json:"fingerprint,omitempty"`
	BatchID            string   `json:"batchId,omitempty"`
	TaskIDs            []string `json:"taskIds"`
}

// OperationView 是远程文件操作（新建文件夹/重命名/删除）的结果。
type OperationView struct {
	OK                 bool   `json:"ok"`
	Code               string `json:"code,omitempty"`
	Message            string `json:"message,omitempty"`
	NeedsPassword      bool   `json:"needsPassword,omitempty"`
	CertificateChanged bool   `json:"certificateChanged,omitempty"`
	Fingerprint        string `json:"fingerprint,omitempty"`
}

// CreateFolderInput 是在远程当前目录新建文件夹。
type CreateFolderInput struct {
	PeerID string `json:"peerId"`
	Parent string `json:"parent"`
	Name   string `json:"name"`
}

// RenamePeerItemInput 是重命名远程项目。
type RenamePeerItemInput struct {
	PeerID  string `json:"peerId"`
	Path    string `json:"path"`
	NewName string `json:"newName"`
}

// DeletePeerItemsInput 是删除远程项目。
type DeletePeerItemsInput struct {
	PeerID string   `json:"peerId"`
	Paths  []string `json:"paths"`
}

// ChooseUploadFiles 用系统对话框选择多个文件，返回本地真实路径。
func (s *Service) ChooseUploadFiles() ([]string, error) {
	if s.app == nil {
		return nil, errors.New("系统对话框尚未就绪，请稍后重试")
	}
	selected, err := s.app.Dialog.OpenFile().
		SetTitle("选择要上传的文件").
		SetButtonText("上传").
		CanChooseFiles(true).
		CanChooseDirectories(false).
		PromptForMultipleSelection()
	if err != nil {
		return nil, fmt.Errorf("无法打开文件选择器：%v", err)
	}
	return cleanLocalPaths(selected), nil
}

// ChooseUploadFolder 用系统对话框选择要上传的文件夹。
func (s *Service) ChooseUploadFolder() (string, error) {
	if s.app == nil {
		return "", errors.New("系统对话框尚未就绪，请稍后重试")
	}
	selected, err := s.app.Dialog.OpenFile().
		SetTitle("选择要上传的文件夹").
		SetButtonText("上传").
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(false).
		PromptForSingleSelection()
	if err != nil {
		return "", fmt.Errorf("无法打开文件夹选择器：%v", err)
	}
	return strings.TrimSpace(selected), nil
}

// InspectUpload 检查待上传项目，列出重名文件和非法名称。
//
// 前端根据 Items[].Exists 与 Items[].Files[].Exists 弹出“覆盖 / 保留两者 / 跳过”，
// 然后把最终决定传给 StartUpload。
func (s *Service) InspectUpload(input UploadInspectInput) UploadInspectView {
	client, device, failure, ok := s.openPeerClient(input.PeerID)
	if !ok {
		result := inspectFailureFromPeer(failure)
		return result
	}
	defer client.Close()

	remoteDir := normalizeRemoteDir(input.RemoteDir)
	ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	entries, err := client.List(ctx, remoteDir)
	cancel()
	if err != nil {
		return inspectFailureFromOperation(s.operationFailure(device, err))
	}
	parent := map[string]peer.Entry{}
	for _, entry := range entries.Entries {
		parent[entry.Name] = entry
	}

	ignoreDSStore := s.store.Snapshot().IgnoreDSStore
	lister := &remoteLister{client: client, cache: map[string]map[string]peer.Entry{}}
	items := make([]UploadItemInspect, 0, len(input.LocalPaths))
	invalid := []InvalidUploadName{}
	for _, localPath := range cleanLocalPaths(input.LocalPaths) {
		name := filepath.Base(localPath)
		if ignoreDSStore && fsguard.IsIgnoredName(name) {
			continue
		}
		info, statErr := os.Stat(localPath)
		if statErr != nil {
			invalid = append(invalid, InvalidUploadName{LocalPath: localPath, Name: name, Message: "文件或文件夹不存在"})
			continue
		}
		if err := fsguard.ValidateName(name); err != nil {
			invalid = append(invalid, InvalidUploadName{LocalPath: localPath, Name: name, Message: fsguard.AsError(err).Message})
			continue
		}
		item := UploadItemInspect{
			LocalPath:     localPath,
			Name:          name,
			SuggestedName: suggestRemoteName(name, parent),
			RemotePath:    remoteJoin(remoteDir, name),
			IsDir:         info.IsDir(),
			Size:          info.Size(),
			Dirs:          []string{},
			Files:         []UploadFileInspect{},
		}
		if _, exists := parent[name]; exists {
			item.Exists = true
		}
		if info.IsDir() {
			item.Size = 0
			dirs, files, walkErr := inspectLocalFolder(localPath, item.RemotePath, item.Exists, lister, ignoreDSStore)
			if walkErr != nil {
				invalid = append(invalid, InvalidUploadName{LocalPath: localPath, Name: name, Message: walkErr.Error()})
				continue
			}
			item.Dirs = dirs
			item.Files = files
			for _, file := range files {
				item.Size += file.Size
			}
		} else {
			item.Files = []UploadFileInspect{{
				LocalPath:    localPath,
				RelativePath: name,
				RemotePath:   item.RemotePath,
				Size:         info.Size(),
				Exists:       item.Exists,
			}}
		}
		items = append(items, item)
	}
	return UploadInspectView{OK: true, Items: items, Invalid: invalid}
}

// StartUpload 先在远程逐级创建目录，再把文件加入传输队列。
func (s *Service) StartUpload(input StartUploadInput) TransferStartView {
	client, device, failure, ok := s.openPeerClient(input.PeerID)
	if !ok {
		return startFailureFromPeer(failure)
	}
	defer client.Close()

	dirs := append([]string{}, input.Dirs...)
	sort.SliceStable(dirs, func(i, j int) bool {
		return pathDepth(dirs[i]) < pathDepth(dirs[j])
	})

	ignoreDSStore := s.store.Snapshot().IgnoreDSStore
	files := make([]transfer.FileSpec, 0, len(input.Files))
	for _, file := range input.Files {
		if ignoreDSStore && fsguard.IsIgnoredName(filepath.Base(file.LocalPath)) {
			continue
		}
		info, err := os.Stat(file.LocalPath)
		if err != nil || info.IsDir() {
			return TransferStartView{OK: false, Code: fsguard.CodeNotFound, Message: fmt.Sprintf("无法读取本地文件：%s", filepath.Base(file.LocalPath)), TaskIDs: []string{}}
		}
		policy, policyErr := fsguard.ParseConflict(file.Conflict)
		if policyErr != nil {
			return TransferStartView{OK: false, Code: fsguard.CodeInvalidName, Message: fsguard.AsError(policyErr).Message, TaskIDs: []string{}}
		}
		files = append(files, transfer.FileSpec{
			LocalPath:  file.LocalPath,
			RemotePath: normalizeRemoteDir(file.RemotePath),
			Size:       info.Size(),
			Conflict:   policy,
		})
	}

	// 先逐级创建远程目录，再把文件加入传输队列。
	for _, dir := range dirs {
		dir = normalizeRemoteDir(dir)
		if dir == "/" {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
		err := client.Mkdir(ctx, dir)
		cancel()
		if err != nil && !peer.IsRemoteCode(err, fsguard.CodeExists) {
			return startFailureFromOperation(s.operationFailure(device, err))
		}
	}

	if len(files) == 0 {
		return TransferStartView{OK: true, BatchID: "", TaskIDs: []string{}}
	}

	endpoint := s.endpointFor(device)
	batchID, taskIDs, err := s.transfers.AddUploads(endpoint, normalizeRemoteDir(input.RemoteDir), files)
	if err != nil {
		return TransferStartView{OK: false, Code: fsguard.CodeInternal, Message: err.Error(), TaskIDs: []string{}}
	}
	s.logInfo("开始上传 %d 个文件到 %s：%s", len(files), device.Name, normalizeRemoteDir(input.RemoteDir))
	return TransferStartView{OK: true, BatchID: batchID, TaskIDs: taskIDs}
}

// StartDownload 把选中的远程文件/文件夹加入下载队列。
func (s *Service) StartDownload(input StartDownloadInput) TransferStartView {
	client, device, failure, ok := s.openPeerClient(input.PeerID)
	if !ok {
		return startFailureFromPeer(failure)
	}
	defer client.Close()

	cfg := s.store.Snapshot()
	ignoreDSStore := cfg.IgnoreDSStore
	downloadDir := strings.TrimSpace(cfg.DownloadDir)
	if downloadDir == "" {
		return TransferStartView{OK: false, Code: fsguard.CodeNotFound, Message: "请先在设置中选择下载位置", TaskIDs: []string{}}
	}
	info, err := os.Stat(downloadDir)
	if err != nil || !info.IsDir() {
		return TransferStartView{OK: false, Code: fsguard.CodeNotFound, Message: "下载位置不存在，请到设置中重新选择", TaskIDs: []string{}}
	}

	specs := []transfer.FileSpec{}
	revealPath := downloadDir
	planner := newDownloadPlanner()
	for _, item := range input.Items {
		remotePath := normalizeRemoteDir(item.Path)
		if remotePath == "/" {
			continue
		}
		name := safeLocalName(firstNonEmptyString(item.Name, path.Base(remotePath)))
		if ignoreDSStore && fsguard.IsIgnoredName(name) {
			continue
		}
		if item.IsDir {
			topTarget := planner.unique(downloadDir, name)
			if err := os.MkdirAll(topTarget, 0o755); err != nil {
				return TransferStartView{OK: false, Code: fsguard.CodePermissionDenied, Message: "无法创建下载文件夹：" + fsguard.AsError(err).Message, TaskIDs: []string{}}
			}
			if err := collectRemoteFiles(client, remotePath, topTarget, 0, planner, &specs, ignoreDSStore); err != nil {
				return startFailureFromOperation(s.operationFailure(device, err))
			}
			if len(input.Items) == 1 {
				revealPath = topTarget
			}
		} else {
			target := planner.unique(downloadDir, name)
			specs = append(specs, transfer.FileSpec{
				LocalPath:  target,
				RemotePath: remotePath,
				Size:       item.Size,
			})
			if len(input.Items) == 1 {
				revealPath = target
			}
		}
	}
	if len(specs) == 0 {
		// 选中的文件夹是空的：目录已经创建好，不需要排队。
		return TransferStartView{OK: true, BatchID: "", TaskIDs: []string{}}
	}

	endpoint := s.endpointFor(device)
	batchID, taskIDs, err := s.transfers.AddDownloads(endpoint, revealPath, specs)
	if err != nil {
		return TransferStartView{OK: false, Code: fsguard.CodeInternal, Message: err.Error(), TaskIDs: []string{}}
	}
	s.logInfo("开始从 %s 下载 %d 个文件", device.Name, len(specs))
	return TransferStartView{OK: true, BatchID: batchID, TaskIDs: taskIDs}
}

// CreateFolder 在远程当前目录新建文件夹。
func (s *Service) CreateFolder(input CreateFolderInput) OperationView {
	name := strings.TrimSpace(input.Name)
	if err := fsguard.ValidateName(name); err != nil {
		return OperationView{OK: false, Code: fsguard.CodeInvalidName, Message: fsguard.AsError(err).Message}
	}
	client, device, failure, ok := s.openPeerClient(input.PeerID)
	if !ok {
		return OperationView{OK: false, Code: failure.Code, Message: failure.Message}
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	err := client.Mkdir(ctx, remoteJoin(normalizeRemoteDir(input.Parent), name))
	cancel()
	if err != nil {
		return s.operationFailure(device, err)
	}
	s.logInfo("已在 %s 新建文件夹：%s", device.Name, name)
	return OperationView{OK: true}
}

// RenamePeerItem 重命名远程项目。
func (s *Service) RenamePeerItem(input RenamePeerItemInput) OperationView {
	name := strings.TrimSpace(input.NewName)
	if err := fsguard.ValidateName(name); err != nil {
		return OperationView{OK: false, Code: fsguard.CodeInvalidName, Message: fsguard.AsError(err).Message}
	}
	client, device, failure, ok := s.openPeerClient(input.PeerID)
	if !ok {
		return OperationView{OK: false, Code: failure.Code, Message: failure.Message}
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	err := client.Rename(ctx, normalizeRemoteDir(input.Path), name)
	cancel()
	if err != nil {
		return s.operationFailure(device, err)
	}
	s.logInfo("已重命名 %s 上的项目：%s → %s", device.Name, input.Path, name)
	return OperationView{OK: true}
}

// DeletePeerItems 删除远程文件或文件夹（文件夹递归删除）。
func (s *Service) DeletePeerItems(input DeletePeerItemsInput) OperationView {
	paths := make([]string, 0, len(input.Paths))
	for _, item := range input.Paths {
		normalized := normalizeRemoteDir(item)
		if normalized == "/" {
			return OperationView{OK: false, Code: fsguard.CodeInvalidName, Message: "不能删除共享根目录"}
		}
		paths = append(paths, normalized)
	}
	if len(paths) == 0 {
		return OperationView{OK: false, Code: fsguard.CodeInvalidName, Message: "请选择要删除的项目"}
	}
	client, device, failure, ok := s.openPeerClient(input.PeerID)
	if !ok {
		return OperationView{OK: false, Code: failure.Code, Message: failure.Message}
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	err := client.Delete(ctx, paths)
	cancel()
	if err != nil {
		return s.operationFailure(device, err)
	}
	s.logInfo("已删除 %s 上的 %d 个项目", device.Name, len(paths))
	return OperationView{OK: true}
}

// GetTransfers 返回当前传输任务快照，供界面初次加载时使用。
func (s *Service) GetTransfers() []TransferTaskView {
	return s.transfers.Snapshot()
}

// CancelTransfer 取消一个传输任务。
func (s *Service) CancelTransfer(taskID string) bool {
	return s.transfers.Cancel(strings.TrimSpace(taskID))
}

// RetryTransfer 重试一个失败或已取消的任务。
func (s *Service) RetryTransfer(taskID string) bool {
	return s.transfers.Retry(strings.TrimSpace(taskID))
}

// ClearFinishedTransfers 清除已经结束的任务记录。
func (s *Service) ClearFinishedTransfers() {
	s.transfers.ClearFinished()
}

// PendingTransfers 返回排队中和进行中的传输数量，供退出确认框使用。
func (s *Service) PendingTransfers() int {
	return s.transfers.PendingCount()
}

// RevealDownload 在访达或资源管理器中显示下载的项目。
func (s *Service) RevealDownload(localPath string) error {
	localPath = strings.TrimSpace(localPath)
	if localPath == "" {
		return errors.New("没有可显示的下载位置")
	}
	if s.app == nil {
		return errors.New("系统文件管理器尚未就绪，请稍后重试")
	}
	selectFile := false
	if info, err := os.Stat(localPath); err == nil {
		selectFile = !info.IsDir()
	} else {
		localPath = filepath.Dir(localPath)
		if _, dirErr := os.Stat(localPath); dirErr != nil {
			return errors.New("下载位置已不存在")
		}
	}
	if err := s.app.Env.OpenFileManager(localPath, selectFile); err != nil {
		return fmt.Errorf("无法打开文件管理器：%v", err)
	}
	return nil
}

// ---- 内部辅助 ----

type remoteLister struct {
	client *peer.Client
	cache  map[string]map[string]peer.Entry
}

func (l *remoteLister) entries(remoteDir string) (map[string]peer.Entry, error) {
	remoteDir = normalizeRemoteDir(remoteDir)
	if cached, ok := l.cache[remoteDir]; ok {
		return cached, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	result, err := l.client.List(ctx, remoteDir)
	cancel()
	if err != nil {
		return nil, err
	}
	entries := map[string]peer.Entry{}
	for _, entry := range result.Entries {
		entries[entry.Name] = entry
	}
	l.cache[remoteDir] = entries
	return entries, nil
}

// inspectLocalFolder 递归收集本地文件夹的目录和文件，并检查远程同名情况。
func inspectLocalFolder(localRoot, remoteRoot string, remoteExists bool, lister *remoteLister, ignoreDSStore bool) ([]string, []UploadFileInspect, error) {
	dirs := []string{normalizeRemoteDir(remoteRoot)}
	files := []UploadFileInspect{}
	walkErr := filepath.WalkDir(localRoot, func(current string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if current == localRoot {
			return nil
		}
		if ignoreDSStore && fsguard.IsIgnoredName(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		relative, relErr := filepath.Rel(localRoot, current)
		if relErr != nil {
			return relErr
		}
		relativeSlash := filepath.ToSlash(relative)
		info, infoErr := os.Stat(current)
		if infoErr != nil {
			return infoErr
		}
		// 远程服务端会拒绝不符合跨平台规则的名称；在本地先检查，避免整个文件夹
		// 上传到一半才失败。
		for _, part := range strings.Split(relativeSlash, "/") {
			if nameErr := fsguard.ValidateName(part); nameErr != nil {
				return fmt.Errorf("“%s”无法上传：%s", part, fsguard.AsError(nameErr).Message)
			}
		}
		if info.IsDir() {
			dirs = append(dirs, remoteJoin(remoteRoot, relativeSlash))
			return nil
		}
		remoteParent := normalizeRemoteDir(remoteJoin(remoteRoot, path.Dir(relativeSlash)))
		exists := false
		if remoteExists {
			entries, listErr := lister.entries(remoteParent)
			if listErr == nil {
				_, exists = entries[path.Base(relativeSlash)]
			}
		}
		files = append(files, UploadFileInspect{
			LocalPath:    current,
			RelativePath: relativeSlash,
			RemotePath:   remoteJoin(remoteRoot, relativeSlash),
			Size:         info.Size(),
			Exists:       exists,
		})
		return nil
	})
	if walkErr != nil {
		return nil, nil, fmt.Errorf("无法读取文件夹：%v", walkErr)
	}
	return dirs, files, nil
}

// collectRemoteFiles 递归列出一个远程目录，并把其中的文件加入下载列表。
func collectRemoteFiles(client *peer.Client, remoteDir, localDir string, depth int, planner *downloadPlanner, specs *[]transfer.FileSpec, ignoreDSStore bool) error {
	if depth > maxDownloadDepth {
		return errors.New("文件夹层级过深，已停止下载")
	}
	ctx, cancel := context.WithTimeout(context.Background(), metadataTimeout)
	result, err := client.List(ctx, remoteDir)
	cancel()
	if err != nil {
		return err
	}
	for _, entry := range result.Entries {
		if ignoreDSStore && fsguard.IsIgnoredName(entry.Name) {
			continue
		}
		name := safeLocalName(entry.Name)
		remotePath := remoteJoin(remoteDir, entry.Name)
		localPath := planner.unique(localDir, name)
		if entry.IsDir {
			if err := os.MkdirAll(localPath, 0o755); err != nil {
				return fmt.Errorf("无法创建本地文件夹：%s", fsguard.AsError(err).Message)
			}
			if err := collectRemoteFiles(client, remotePath, localPath, depth+1, planner, specs, ignoreDSStore); err != nil {
				return err
			}
			continue
		}
		*specs = append(*specs, transfer.FileSpec{
			LocalPath:  localPath,
			RemotePath: remotePath,
			Size:       entry.Size,
		})
	}
	return nil
}

// downloadPlanner 为一次下载预留本地文件名，避免同一批任务写入同一个路径。
type downloadPlanner struct {
	used map[string]bool
}

func newDownloadPlanner() *downloadPlanner {
	return &downloadPlanner{used: map[string]bool{}}
}

// unique 返回 dir 下未被本批次占用、磁盘上也不存在的名称。
func (p *downloadPlanner) unique(dir, name string) string {
	extension := path.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		stem = name
		extension = ""
	}
	for index := 0; index < 100000; index++ {
		candidateName := name
		if index > 0 {
			candidateName = fmt.Sprintf("%s (%d)%s", stem, index, extension)
		}
		candidate := filepath.Join(dir, candidateName)
		if p.used[candidate] {
			continue
		}
		if _, err := os.Lstat(candidate); err == nil {
			continue
		}
		if _, err := os.Lstat(candidate + transfer.DownloadTempSuffix); err == nil {
			continue
		}
		p.used[candidate] = true
		return candidate
	}
	p.used[filepath.Join(dir, name)] = true
	return filepath.Join(dir, name)
}

// openPeerClient 使用当前浏览会话或系统钥匙串中的密码创建客户端。
func (s *Service) openPeerClient(peerID string) (*peer.Client, discovery.Device, PeerPathView, bool) {
	device, found := s.discovery.Find(strings.TrimSpace(peerID))
	if !found {
		return nil, device, peerFailure(codeNotFound, "设备不存在或已离线"), false
	}
	device, err := s.ensureDeviceID(device)
	if err != nil {
		return nil, device, failureFor(s.deviceView(device), codeOffline, err.Error()), false
	}
	credentials, hasSession := s.session(device.ID)
	if !hasSession {
		username := s.peerUsername(device.ID)
		password, keyErr := s.storedPassword(device.ID)
		if keyErr != nil || password == "" {
			return nil, device, needsPasswordFailure(s.deviceView(device), codeNeedsPassword, "请输入访问密码"), false
		}
		credentials = peerCredentials{username: username, password: password}
		s.setSession(device.ID, credentials)
	}
	client := peer.NewClient(device.Address, device.Port, credentials.username, credentials.password, s.trustedFingerprint(device))
	return client, device, PeerPathView{}, true
}

func (s *Service) endpointFor(device discovery.Device) transfer.PeerEndpoint {
	credentials, _ := s.session(device.ID)
	return transfer.PeerEndpoint{
		ID:          device.ID,
		Address:     device.Address,
		Port:        device.Port,
		Username:    credentials.username,
		Password:    credentials.password,
		Fingerprint: s.trustedFingerprint(device),
	}
}

// operationFailure 把设备通道错误转换为操作结果。
func (s *Service) operationFailure(device discovery.Device, err error) OperationView {
	view := s.handlePeerError(device, err, "", false)
	return OperationView{
		OK:                 view.OK,
		Code:               view.Code,
		Message:            view.Message,
		NeedsPassword:      view.NeedsPassword,
		CertificateChanged: view.CertificateChanged,
		Fingerprint:        view.Fingerprint,
	}
}

func inspectFailureFromPeer(view PeerPathView) UploadInspectView {
	return UploadInspectView{
		OK:                 false,
		Code:               view.Code,
		Message:            view.Message,
		NeedsPassword:      view.NeedsPassword,
		CertificateChanged: view.CertificateChanged,
		Fingerprint:        view.Fingerprint,
		Items:              []UploadItemInspect{},
		Invalid:            []InvalidUploadName{},
	}
}

func inspectFailureFromOperation(view OperationView) UploadInspectView {
	return UploadInspectView{
		OK:                 false,
		Code:               view.Code,
		Message:            view.Message,
		NeedsPassword:      view.NeedsPassword,
		CertificateChanged: view.CertificateChanged,
		Fingerprint:        view.Fingerprint,
		Items:              []UploadItemInspect{},
		Invalid:            []InvalidUploadName{},
	}
}

func startFailureFromPeer(view PeerPathView) TransferStartView {
	return TransferStartView{
		OK:                 false,
		Code:               view.Code,
		Message:            view.Message,
		NeedsPassword:      view.NeedsPassword,
		CertificateChanged: view.CertificateChanged,
		Fingerprint:        view.Fingerprint,
		TaskIDs:            []string{},
	}
}

func startFailureFromOperation(view OperationView) TransferStartView {
	return TransferStartView{
		OK:                 false,
		Code:               view.Code,
		Message:            view.Message,
		NeedsPassword:      view.NeedsPassword,
		CertificateChanged: view.CertificateChanged,
		Fingerprint:        view.Fingerprint,
		TaskIDs:            []string{},
	}
}

func cleanLocalPaths(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func normalizeRemoteDir(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "/" {
		return "/"
	}
	return "/" + strings.Trim(value, "/")
}

func remoteJoin(dir, name string) string {
	dir = normalizeRemoteDir(dir)
	name = strings.Trim(strings.ReplaceAll(name, "\\", "/"), "/")
	if name == "" || name == "." {
		return dir
	}
	if dir == "/" {
		return "/" + name
	}
	return dir + "/" + name
}

func pathDepth(value string) int {
	return strings.Count(normalizeRemoteDir(value), "/")
}

// safeLocalName 把远程名称转换为当前系统可用的本地文件名。
func safeLocalName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名"
	}
	if fsguard.ValidateName(name) == nil {
		return name
	}
	replacer := strings.NewReplacer(
		"/", "_", "\\", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_",
	)
	name = replacer.Replace(name)
	name = strings.TrimRight(name, " .")
	if name == "" || name == "." || name == ".." {
		name = "未命名"
	}
	if fsguard.ValidateName(name) != nil {
		name = "未命名"
	}
	return name
}

// suggestRemoteName 生成“名称 (1).扩展名”形式的不冲突名称。
func suggestRemoteName(name string, existing map[string]peer.Entry) string {
	if _, taken := existing[name]; !taken {
		return name
	}
	extension := path.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		stem = name
		extension = ""
	}
	for index := 1; index < 100000; index++ {
		candidate := fmt.Sprintf("%s (%d)%s", stem, index, extension)
		if _, taken := existing[candidate]; !taken {
			return candidate
		}
	}
	return name
}

// ensure config import is used by the download directory check.
