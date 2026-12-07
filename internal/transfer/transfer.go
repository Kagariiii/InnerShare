// Package transfer 管理上传/下载任务队列、进度、取消与重试。
//
// 约定：
//   - 同时最多运行 3 个任务，其余按加入顺序排队；
//   - 每 300 毫秒通过回调向前端推送一次完整任务列表；
//   - 下载先写入 "<目标名>.innershare-download"，完成后再改名；
//   - 下载失败保留临时文件，重试时用 Range 从断点继续；
//   - 取消下载会删除本地未完成文件；取消上传会让服务端删除 .part 临时文件。
package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/logx"
	"com.innershare.app/internal/peer"
	"com.innershare.app/internal/supervise"
)

const (
	// MaxRunning 是同时运行的任务上限（蓝图：最多 3 个）。
	MaxRunning = 3
	// progressInterval 是进度推送间隔。
	progressInterval = 300 * time.Millisecond
	// DownloadTempSuffix 是下载未完成文件的扩展名。
	DownloadTempSuffix = ".innershare-download"
	// copyBufferSize 是流式复制的缓冲区大小，避免把大文件读进内存。
	copyBufferSize = 128 * 1024
)

// Direction 是传输方向。
type Direction string

const (
	DirectionDownload Direction = "download"
	DirectionUpload   Direction = "upload"
)

// Status 是任务状态。
type Status string

const (
	StatusQueued    Status = "queued"
	StatusRunning   Status = "running"
	StatusCompleted Status = "completed"
	StatusFailed    Status = "failed"
	StatusCanceled  Status = "canceled"
)

// Text 返回状态的中文名称。
func (s Status) Text() string {
	switch s {
	case StatusQueued:
		return "排队中"
	case StatusRunning:
		return "进行中"
	case StatusCompleted:
		return "完成"
	case StatusFailed:
		return "失败"
	case StatusCanceled:
		return "已取消"
	default:
		return string(s)
	}
}

func (s Status) terminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCanceled
}

// PeerEndpoint 是传输所需的远程设备连接信息。
type PeerEndpoint struct {
	ID          string
	Address     string
	Port        int
	Username    string
	Password    string
	Fingerprint string
}

func (p PeerEndpoint) newClient() *peer.Client {
	return peer.NewClient(p.Address, p.Port, p.Username, p.Password, p.Fingerprint)
}

// FileSpec 描述一个要上传或下载的文件。
type FileSpec struct {
	LocalPath  string
	RemotePath string
	Size       int64
	Conflict   fsguard.ConflictPolicy
}

// TaskView 是推送给前端的任务快照。
type TaskView struct {
	ID          string    `json:"id"`
	BatchID     string    `json:"batchId"`
	Direction   Direction `json:"direction"`
	Name        string    `json:"name"`
	LocalPath   string    `json:"localPath"`
	RemotePath  string    `json:"remotePath"`
	Total       int64     `json:"total"`
	Transferred int64     `json:"transferred"`
	Speed       int64     `json:"speed"`
	Status      Status    `json:"status"`
	StatusText  string    `json:"statusText"`
	Error       string    `json:"error,omitempty"`
}

// BatchResult 是一批传输全部结束后的汇总。
type BatchResult struct {
	BatchID    string    `json:"batchId"`
	PeerID     string    `json:"peerId,omitempty"`
	Kind       Direction `json:"kind"`
	LocalPath  string    `json:"localPath,omitempty"`
	RemotePath string    `json:"remotePath,omitempty"`
	Total      int       `json:"total"`
	Completed  int       `json:"completed"`
	Failed     int       `json:"failed"`
	Canceled   int       `json:"canceled"`
	Message    string    `json:"message,omitempty"`
}

type task struct {
	mu sync.Mutex

	id          string
	batchID     string
	direction   Direction
	name        string
	localPath   string
	remotePath  string
	total       int64
	transferred int64
	speed       int64
	status      Status
	errText     string
	conflict    fsguard.ConflictPolicy
	endpoint    PeerEndpoint

	ctx             context.Context
	cancel          context.CancelFunc
	cancelRequested bool

	lastBytes  int64
	lastSample time.Time

	run func(context.Context, *task) error
}

func (t *task) snapshotLocked(now time.Time) TaskView {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status == StatusRunning && !t.lastSample.IsZero() {
		elapsed := now.Sub(t.lastSample).Seconds()
		if elapsed > 0 {
			delta := t.transferred - t.lastBytes
			if delta < 0 {
				delta = 0
			}
			t.speed = int64(float64(delta) / elapsed)
		}
		t.lastBytes = t.transferred
		t.lastSample = now
	} else if t.status != StatusRunning {
		t.speed = 0
	}
	return TaskView{
		ID:          t.id,
		BatchID:     t.batchID,
		Direction:   t.direction,
		Name:        t.name,
		LocalPath:   t.localPath,
		RemotePath:  t.remotePath,
		Total:       t.total,
		Transferred: t.transferred,
		Speed:       t.speed,
		Status:      t.status,
		StatusText:  t.status.Text(),
		Error:       t.errText,
	}
}

func (t *task) start() {
	t.mu.Lock()
	t.status = StatusRunning
	t.errText = ""
	t.lastBytes = t.transferred
	t.lastSample = time.Now()
	t.mu.Unlock()
}

func (t *task) finish(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancelRequested = t.cancelRequested || t.ctx.Err() != nil
	if t.cancelRequested {
		t.status = StatusCanceled
		t.errText = ""
		t.speed = 0
		return
	}
	if err != nil {
		t.status = StatusFailed
		t.errText = errorText(err)
		t.speed = 0
		return
	}
	t.status = StatusCompleted
	t.errText = ""
	if t.total >= 0 {
		t.transferred = t.total
	}
	t.speed = 0
}

func (t *task) isTerminal() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status.terminal()
}

func (t *task) isRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status == StatusRunning
}

func (t *task) setTransferred(value int64) {
	t.mu.Lock()
	t.transferred = value
	t.mu.Unlock()
}

func (t *task) addTransferred(delta int64) {
	t.mu.Lock()
	t.transferred += delta
	t.mu.Unlock()
}

func (t *task) setTotal(value int64) {
	t.mu.Lock()
	t.total = value
	t.mu.Unlock()
}

func (t *task) setLocalPath(value string) {
	t.mu.Lock()
	t.localPath = value
	t.name = filepath.Base(value)
	t.mu.Unlock()
}

func (t *task) setRemotePath(value string) {
	t.mu.Lock()
	t.remotePath = value
	t.mu.Unlock()
}

func (t *task) totalSize() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}

type batchState struct {
	id         string
	peerID     string
	kind       Direction
	localPath  string
	remotePath string
	taskIDs    []string
	reported   bool
}

// Manager 是传输队列。
type Manager struct {
	mu   sync.Mutex
	cond *sync.Cond

	queue   []*task
	tasks   map[string]*task
	order   []string
	batches map[string]*batchState

	running    int
	maxRunning int
	closed     bool

	emit      func([]TaskView)
	emitBatch func(BatchResult)
	logger    *logx.Logger

	notify chan struct{}
	done   chan struct{}

	sequence int64
}

// NewManager 创建传输队列并启动调度与进度推送协程。
// emit 为 nil 时不会推送，便于测试。
func NewManager(emit func([]TaskView), loggers ...*logx.Logger) *Manager {
	var logger *logx.Logger
	if len(loggers) > 0 {
		logger = loggers[0]
	}
	manager := &Manager{
		tasks:      map[string]*task{},
		batches:    map[string]*batchState{},
		maxRunning: MaxRunning,
		emit:       emit,
		logger:     logger,
		notify:     make(chan struct{}, 1),
		done:       make(chan struct{}),
	}
	manager.cond = sync.NewCond(&manager.mu)
	supervise.Loop(manager.logger, "传输调度", supervise.DefaultRestartDelay, manager.done, manager.scheduler)
	supervise.Loop(manager.logger, "传输进度推送", supervise.DefaultRestartDelay, manager.done, manager.progressLoop)
	return manager
}

// SetBatchCompleteListener 注册批次完成回调。
func (m *Manager) SetBatchCompleteListener(listener func(BatchResult)) {
	m.mu.Lock()
	m.emitBatch = listener
	m.mu.Unlock()
}

// Snapshot 返回当前所有任务的快照。
func (m *Manager) Snapshot() []TaskView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *Manager) snapshotLocked() []TaskView {
	now := time.Now()
	views := make([]TaskView, 0, len(m.order))
	for _, id := range m.order {
		if item, ok := m.tasks[id]; ok {
			views = append(views, item.snapshotLocked(now))
		}
	}
	return views
}

// PendingCount 返回排队中和进行中的任务数量。
func (m *Manager) PendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, item := range m.tasks {
		if item.isRunning() {
			count++
			continue
		}
		item.mu.Lock()
		status := item.status
		item.mu.Unlock()
		if status == StatusQueued {
			count++
		}
	}
	return count
}

// AddDownloads 添加一批下载任务，返回批次 ID。localPath 用于完成后在文件管理器中显示。
func (m *Manager) AddDownloads(endpoint PeerEndpoint, localPath string, files []FileSpec) (string, []string, error) {
	valid := make([]FileSpec, 0, len(files))
	for _, file := range files {
		if strings.TrimSpace(file.LocalPath) != "" && strings.TrimSpace(file.RemotePath) != "" {
			valid = append(valid, file)
		}
	}
	if len(valid) == 0 {
		return "", nil, errors.New("没有可下载的文件")
	}
	return m.addBatch(endpoint, DirectionDownload, localPath, "", valid)
}

// AddUploads 添加一批上传任务，返回批次 ID。
func (m *Manager) AddUploads(endpoint PeerEndpoint, remotePath string, files []FileSpec) (string, []string, error) {
	valid := make([]FileSpec, 0, len(files))
	for _, file := range files {
		if strings.TrimSpace(file.LocalPath) != "" && strings.TrimSpace(file.RemotePath) != "" {
			valid = append(valid, file)
		}
	}
	if len(valid) == 0 {
		return "", nil, errors.New("没有可上传的文件")
	}
	return m.addBatch(endpoint, DirectionUpload, "", remotePath, valid)
}

// addBatch 在持有 m.mu 的情况下一次性建立批次和全部任务，
// 避免调度器在批次尚未登记完整时提前启动任务。
func (m *Manager) addBatch(endpoint PeerEndpoint, direction Direction, localPath, remotePath string, files []FileSpec) (string, []string, error) {
	m.mu.Lock()
	m.sequence++
	batchID := fmt.Sprintf("%s-%d", direction, m.sequence)
	batch := &batchState{
		id:         batchID,
		peerID:     endpoint.ID,
		kind:       direction,
		localPath:  localPath,
		remotePath: remotePath,
	}
	m.batches[batchID] = batch
	ids := make([]string, 0, len(files))
	for _, file := range files {
		item := m.newTaskLocked(batchID, direction, endpoint, file)
		batch.taskIDs = append(batch.taskIDs, item.id)
		ids = append(ids, item.id)
	}
	m.cond.Broadcast()
	m.mu.Unlock()
	m.wake()
	return batchID, ids, nil
}

func (m *Manager) newTaskLocked(batchID string, direction Direction, endpoint PeerEndpoint, file FileSpec) *task {
	m.sequence++
	ctx, cancel := context.WithCancel(context.Background())
	id := fmt.Sprintf("%s-%d", direction, m.sequence)
	name := filepath.Base(file.RemotePath)
	if direction == DirectionDownload {
		name = filepath.Base(file.LocalPath)
	}
	conflict := file.Conflict
	if conflict == "" {
		conflict = fsguard.ConflictFail
	}
	item := &task{
		id:         id,
		batchID:    batchID,
		direction:  direction,
		name:       name,
		localPath:  file.LocalPath,
		remotePath: file.RemotePath,
		total:      file.Size,
		status:     StatusQueued,
		conflict:   conflict,
		endpoint:   endpoint,
		ctx:        ctx,
		cancel:     cancel,
		lastSample: time.Now(),
	}
	if direction == DirectionDownload {
		item.run = runDownload
	} else {
		item.run = runUpload
	}
	m.tasks[id] = item
	m.order = append(m.order, id)
	m.queue = append(m.queue, item)
	return item
}

// Cancel 取消一个任务。已经结束的任务返回 false。
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	item, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return false
	}
	item.mu.Lock()
	if item.status.terminal() {
		item.mu.Unlock()
		m.mu.Unlock()
		return false
	}
	wasQueued := item.status == StatusQueued
	item.cancelRequested = true
	item.cancel()
	if wasQueued {
		item.status = StatusCanceled
	}
	item.mu.Unlock()
	if wasQueued {
		m.removeFromQueueLocked(item)
	}
	result := m.checkBatchLocked(item.batchID)
	m.cond.Broadcast()
	m.mu.Unlock()

	if wasQueued && m.emitBatch != nil && result != nil {
		m.emitBatch(*result)
	}
	m.wake()
	return true
}

// Retry 重新排队一个失败或已取消的任务。
// 下载会保留已有的 .innershare-download 文件，任务开始时自动从断点继续。
func (m *Manager) Retry(id string) bool {
	m.mu.Lock()
	item, ok := m.tasks[id]
	if !ok {
		m.mu.Unlock()
		return false
	}
	item.mu.Lock()
	status := item.status
	if status != StatusFailed && status != StatusCanceled {
		item.mu.Unlock()
		m.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	item.ctx = ctx
	item.cancel = cancel
	item.status = StatusQueued
	item.errText = ""
	item.speed = 0
	item.cancelRequested = false
	item.lastBytes = 0
	item.lastSample = time.Now()
	transferred := int64(0)
	if item.direction == DirectionDownload {
		if info, err := os.Stat(item.localPath + DownloadTempSuffix); err == nil && !info.IsDir() {
			transferred = info.Size()
		}
	}
	item.transferred = transferred
	item.mu.Unlock()

	if batch, exists := m.batches[item.batchID]; exists {
		batch.reported = false
	}
	m.removeFromQueueLocked(item)
	m.queue = append(m.queue, item)
	m.cond.Broadcast()
	m.mu.Unlock()
	m.wake()
	return true
}

func (m *Manager) removeFromQueueLocked(target *task) {
	for index, item := range m.queue {
		if item == target {
			m.queue = append(m.queue[:index], m.queue[index+1:]...)
			return
		}
	}
}

// ClearFinished 移除已完成、失败和已取消的任务记录，并删除失败下载的临时文件。
func (m *Manager) ClearFinished() {
	m.mu.Lock()
	keep := make([]string, 0, len(m.order))
	removedBatches := map[string]bool{}
	for _, id := range m.order {
		item, ok := m.tasks[id]
		if !ok {
			continue
		}
		if !item.isTerminal() {
			keep = append(keep, id)
			continue
		}
		item.mu.Lock()
		direction := item.direction
		localPath := item.localPath
		item.mu.Unlock()
		if direction == DirectionDownload {
			_ = os.Remove(localPath + DownloadTempSuffix)
		}
		delete(m.tasks, id)
		removedBatches[item.batchID] = true
	}
	m.order = keep
	for batchID := range removedBatches {
		delete(m.batches, batchID)
	}
	m.mu.Unlock()
	m.wake()
}

// CancelAll 取消全部排队和进行中的任务，用于退出程序。
func (m *Manager) CancelAll() {
	m.mu.Lock()
	for _, item := range m.tasks {
		item.mu.Lock()
		if !item.status.terminal() {
			item.cancelRequested = true
			item.cancel()
			if item.status == StatusQueued {
				item.status = StatusCanceled
			}
		}
		item.mu.Unlock()
	}
	m.queue = nil
	m.cond.Broadcast()
	m.mu.Unlock()
	m.wake()
}

// Close 停止调度与进度推送。
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.cond.Broadcast()
	m.mu.Unlock()
	close(m.done)
}

func (m *Manager) scheduler() {
	for {
		m.mu.Lock()
		for !m.closed && (len(m.queue) == 0 || m.running >= m.maxRunning) {
			m.cond.Wait()
		}
		if m.closed {
			m.mu.Unlock()
			return
		}
		item := m.queue[0]
		m.queue = m.queue[1:]
		if item.isTerminal() {
			m.mu.Unlock()
			continue
		}
		m.running++
		item.start()
		m.mu.Unlock()
		m.wake()

		go func(current *task) {
			var runErr error
			panicErr := supervise.Run(m.logger, "传输任务", func() {
				runErr = current.run(current.ctx, current)
			})
			if panicErr != nil {
				runErr = panicErr
			}
			m.finish(current, runErr)
		}(item)
	}
}

func (m *Manager) finish(item *task, err error) {
	item.finish(err)
	m.mu.Lock()
	m.running--
	var batchResult *BatchResult
	if result := m.checkBatchLocked(item.batchID); result != nil {
		batchResult = result
	}
	m.cond.Broadcast()
	m.mu.Unlock()

	if batchResult != nil && m.emitBatch != nil {
		m.emitBatch(*batchResult)
	}
	m.wake()
}

// checkBatchLocked 检查一批任务是否全部结束。调用方必须持有 m.mu。
func (m *Manager) checkBatchLocked(batchID string) *BatchResult {
	batch, ok := m.batches[batchID]
	if !ok || batch.reported {
		return nil
	}
	result := BatchResult{
		BatchID:    batch.id,
		PeerID:     batch.peerID,
		Kind:       batch.kind,
		LocalPath:  batch.localPath,
		RemotePath: batch.remotePath,
	}
	terminal := 0
	for _, id := range batch.taskIDs {
		item, exists := m.tasks[id]
		if !exists {
			terminal++
			continue
		}
		item.mu.Lock()
		status := item.status
		errText := item.errText
		item.mu.Unlock()
		result.Total++
		switch status {
		case StatusCompleted:
			result.Completed++
			terminal++
		case StatusFailed:
			result.Failed++
			terminal++
			if result.Message == "" {
				result.Message = errText
			}
		case StatusCanceled:
			result.Canceled++
			terminal++
		}
	}
	if terminal < len(batch.taskIDs) {
		return nil
	}
	batch.reported = true
	return &result
}

func (m *Manager) progressLoop() {
	ticker := time.NewTicker(progressInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.done:
			return
		case <-m.notify:
		case <-ticker.C:
			if !m.hasActiveLockedSafe() {
				continue
			}
		}
		if m.emit == nil {
			continue
		}
		m.emit(m.Snapshot())
	}
}

func (m *Manager) hasActiveLockedSafe() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.tasks {
		if !item.isTerminal() {
			return true
		}
	}
	return false
}

func (m *Manager) wake() {
	select {
	case m.notify <- struct{}{}:
	default:
	}
}

// ---- 具体任务实现 ----

func runDownload(ctx context.Context, item *task) error {
	client := item.endpoint.newClient()
	defer client.Close()

	tempPath := item.localPath + DownloadTempSuffix
	offset := int64(0)
	if info, err := os.Stat(tempPath); err == nil && !info.IsDir() {
		offset = info.Size()
	}

	stream, err := client.Download(ctx, item.remotePath, offset)
	if err != nil {
		return err
	}
	defer stream.Close()

	file, start, err := openDownloadTemp(tempPath, offset, stream)
	if err != nil {
		return err
	}
	success := false
	defer func() {
		if !success && ctx.Err() != nil {
			_ = file.Close()
			_ = os.Remove(tempPath)
		}
	}()

	if stream.Total >= 0 {
		item.setTotal(stream.Total)
	}
	item.setTransferred(start)

	buffer := make([]byte, copyBufferSize)
	written := start
	for {
		if err := ctx.Err(); err != nil {
			_ = file.Close()
			return err
		}
		read, readErr := stream.Body.Read(buffer)
		if read > 0 {
			if _, writeErr := file.Write(buffer[:read]); writeErr != nil {
				_ = file.Close()
				return fmt.Errorf("无法写入本地文件：%s", fsguard.AsError(writeErr).Message)
			}
			written += int64(read)
			item.setTransferred(written)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = file.Close()
			return downloadError(ctx, readErr)
		}
	}

	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("无法写入本地文件：%s", fsguard.AsError(err).Message)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("无法写入本地文件：%s", fsguard.AsError(err).Message)
	}

	if total := item.totalSize(); total >= 0 && written != total {
		return fmt.Errorf("下载不完整（已收到 %d 字节，共 %d 字节），请重试", written, total)
	}

	finalPath := item.localPath
	if _, statErr := os.Lstat(finalPath); statErr == nil {
		// 目标在下载期间被其他程序占用，重新选择一个名称。
		finalPath = UniqueLocalPath(filepath.Dir(item.localPath), filepath.Base(item.localPath))
	}
	if err := os.Rename(tempPath, finalPath); err != nil {
		return fmt.Errorf("无法保存下载文件：%s", fsguard.AsError(err).Message)
	}
	item.setLocalPath(finalPath)
	success = true
	return nil
}

// openDownloadTemp 打开（或创建）下载临时文件，并根据服务端响应决定写入位置。
func openDownloadTemp(tempPath string, requestedOffset int64, stream *peer.DownloadStream) (*os.File, int64, error) {
	flags := os.O_CREATE | os.O_WRONLY
	file, err := os.OpenFile(tempPath, flags, 0o600)
	if err != nil {
		return nil, 0, fmt.Errorf("无法创建下载临时文件：%s", fsguard.AsError(err).Message)
	}
	if stream.Resumed {
		start := stream.Start
		if start < 0 {
			start = 0
		}
		if err := file.Truncate(start); err != nil {
			_ = file.Close()
			return nil, 0, fmt.Errorf("无法写入下载临时文件：%s", fsguard.AsError(err).Message)
		}
		if _, err := file.Seek(start, io.SeekStart); err != nil {
			_ = file.Close()
			return nil, 0, fmt.Errorf("无法写入下载临时文件：%s", fsguard.AsError(err).Message)
		}
		return file, start, nil
	}
	// 服务端没有接受 Range（或从 0 开始），截断后重新写入。
	if err := file.Truncate(0); err != nil {
		_ = file.Close()
		return nil, 0, fmt.Errorf("无法写入下载临时文件：%s", fsguard.AsError(err).Message)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, 0, fmt.Errorf("无法写入下载临时文件：%s", fsguard.AsError(err).Message)
	}
	return file, 0, nil
}

func runUpload(ctx context.Context, item *task) error {
	client := item.endpoint.newClient()
	defer client.Close()

	file, err := os.Open(item.localPath)
	if err != nil {
		return fmt.Errorf("无法读取本地文件：%s", fsguard.AsError(err).Message)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("无法读取本地文件：%s", fsguard.AsError(err).Message)
	}
	if info.IsDir() {
		return errors.New("不能上传文件夹本身，请选择其中的文件")
	}
	item.setTotal(info.Size())
	item.setTransferred(0)

	reader := &progressReader{reader: file, task: item}
	result, err := client.Upload(ctx, item.remotePath, reader, info.Size(), item.conflict)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if result.Size > 0 {
		item.setTotal(result.Size)
		item.setTransferred(result.Size)
	}
	if result.Name != "" && result.Name != path.Base(item.remotePath) {
		item.setRemotePath(path.Join(path.Dir(item.remotePath), result.Name))
	}
	return nil
}

type progressReader struct {
	reader io.Reader
	task   *task
}

func (r *progressReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	if n > 0 {
		r.task.addTransferred(int64(n))
	}
	return n, err
}

func downloadError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if peer.IsNetworkError(err) {
		return err
	}
	return errors.New("传输中断，请检查网络连接后重试")
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	var remote *peer.RemoteError
	if errors.As(err, &remote) {
		if strings.TrimSpace(remote.Message) != "" {
			return remote.Message
		}
	}
	var network *peer.NetworkError
	if errors.As(err, &network) {
		if strings.TrimSpace(network.Message) != "" {
			return network.Message
		}
	}
	if errors.Is(err, context.Canceled) {
		return "传输已取消"
	}
	message := strings.TrimSpace(err.Error())
	if message == "" {
		return "传输失败"
	}
	return message
}

// UniqueLocalPath 返回 dir/name；若同名文件已存在（或存在未完成的下载临时文件），
// 自动改为“名称 (1).扩展名”“名称 (2).扩展名”。
func UniqueLocalPath(dir, name string) string {
	candidate := filepath.Join(dir, name)
	if !localPathTaken(candidate) {
		return candidate
	}
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		stem = name
		extension = ""
	}
	for index := 1; index < 100000; index++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, index, extension))
		if !localPathTaken(next) {
			return next
		}
	}
	return candidate
}

func localPathTaken(candidate string) bool {
	if _, err := os.Lstat(candidate); err == nil {
		return true
	}
	if _, err := os.Lstat(candidate + DownloadTempSuffix); err == nil {
		return true
	}
	return false
}
