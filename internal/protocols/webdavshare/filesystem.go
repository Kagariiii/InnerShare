package webdavshare

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"com.innershare.app/internal/fsguard"

	"golang.org/x/net/webdav"
)

// fileSystem 把 webdav.FileSystem 接口委托给 fsguard。
type fileSystem struct {
	guard *fsguard.Guard
}

func newFileSystem(guard *fsguard.Guard) *fileSystem {
	return &fileSystem{guard: guard}
}

func (fs *fileSystem) Mkdir(_ context.Context, name string, _ os.FileMode) error {
	rel, err := relPath(name)
	if err != nil {
		return translateError(name, err)
	}
	if rel == "" {
		return &os.PathError{Op: "mkdir", Path: name, Err: os.ErrExist}
	}
	if isFinderJunk(path.Base(rel)) {
		// 访达偶尔会尝试创建 ._ 开头的资源分支目录；直接忽略，不写入磁盘。
		return nil
	}
	return translateError(name, fs.guard.Mkdir(rel))
}

func (fs *fileSystem) OpenFile(ctx context.Context, name string, flag int, _ os.FileMode) (webdav.File, error) {
	rel, err := relPath(name)
	if err != nil {
		return nil, translateError(name, err)
	}
	if rel != "" && isFinderJunk(path.Base(rel)) {
		if isWriteFlag(flag) {
			// 接受写入但丢弃内容，客户端会以为 ._ 文件保存成功。
			return &discardFile{name: path.Base(rel)}, nil
		}
		return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrNotExist}
	}

	// x/net/webdav 在处理 PROPPATCH 时会以 O_RDWR 打开已存在的资源，
	// 只为检查是否支持自定义属性。这里必须返回只读句柄，绝不能走上传
	// 临时文件流程，否则会把原文件截断成空文件。
	if flag == os.O_RDWR {
		info, statErr := fs.guard.Stat(rel)
		if statErr != nil {
			return nil, translateError(name, statErr)
		}
		if info.IsDir() {
			return fs.openDir(name, rel, info)
		}
		file, openErr := fs.guard.Open(rel)
		if openErr != nil {
			return nil, translateError(name, openErr)
		}
		return file, nil
	}

	if isWriteFlag(flag) {
		if rel == "" {
			return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
		}
		if flag&os.O_APPEND != 0 {
			return nil, &os.PathError{Op: "open", Path: name, Err: errors.New("不支持追加写入")}
		}
		if flag&os.O_CREATE == 0 {
			if _, statErr := fs.guard.Stat(rel); statErr != nil {
				return nil, translateError(name, statErr)
			}
		}
		if info, statErr := fs.guard.Stat(rel); statErr == nil && info.IsDir() {
			return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
		}
		policy := fsguard.ConflictOverwrite
		if flag&os.O_EXCL != 0 {
			policy = fsguard.ConflictFail
		}
		upload, createErr := fs.guard.CreateUpload(rel, policy)
		if createErr != nil {
			return nil, translateError(name, createErr)
		}
		return &uploadFile{upload: upload, name: path.Base(rel), ctx: ctx}, nil
	}

	info, err := fs.guard.Stat(rel)
	if err != nil {
		return nil, translateError(name, err)
	}
	if info.IsDir() {
		return fs.openDir(name, rel, info)
	}
	file, err := fs.guard.Open(rel)
	if err != nil {
		return nil, translateError(name, err)
	}
	return file, nil
}

func (fs *fileSystem) openDir(name, rel string, info os.FileInfo) (webdav.File, error) {
	resolved, err := fs.guard.Resolve(rel)
	if err != nil {
		return nil, translateError(name, err)
	}
	file, err := os.Open(resolved)
	if err != nil {
		return nil, translateError(name, err)
	}
	return &dirFile{File: file, guard: fs.guard, rel: rel, name: info.Name()}, nil
}

func (fs *fileSystem) RemoveAll(_ context.Context, name string) error {
	rel, err := relPath(name)
	if err != nil {
		return translateError(name, err)
	}
	if rel == "" {
		return &os.PathError{Op: "remove", Path: name, Err: os.ErrPermission}
	}
	if isFinderJunk(path.Base(rel)) {
		return nil
	}
	return translateError(name, fs.guard.Remove(rel))
}

func (fs *fileSystem) Rename(_ context.Context, oldName, newName string) error {
	oldRel, err := relPath(oldName)
	if err != nil {
		return translateError(oldName, err)
	}
	newRel, err := relPath(newName)
	if err != nil {
		return translateError(newName, err)
	}
	if oldRel == "" || newRel == "" {
		return &os.PathError{Op: "rename", Path: oldName, Err: os.ErrPermission}
	}
	if isFinderJunk(path.Base(oldRel)) || isFinderJunk(path.Base(newRel)) {
		return nil
	}
	return translateError(oldName, fs.guard.Move(oldRel, newRel, false))
}

func (fs *fileSystem) Stat(_ context.Context, name string) (os.FileInfo, error) {
	rel, err := relPath(name)
	if err != nil {
		return nil, translateError(name, err)
	}
	if rel != "" && isFinderJunk(path.Base(rel)) {
		return nil, &os.PathError{Op: "stat", Path: name, Err: os.ErrNotExist}
	}
	info, err := fs.guard.Stat(rel)
	if err != nil {
		return nil, translateError(name, err)
	}
	return info, nil
}

// dirFile 是共享目录的只读句柄。Readdir 使用 fsguard.List，
// 因此会隐藏 .part 临时文件、指向共享目录外的符号链接，以及访达垃圾文件。
type dirFile struct {
	*os.File
	guard   *fsguard.Guard
	rel     string
	name    string
	loaded  bool
	entries []os.FileInfo
	offset  int
}

func (d *dirFile) Readdir(count int) ([]os.FileInfo, error) {
	if !d.loaded {
		items, err := d.guard.List(d.rel)
		if err != nil {
			return nil, translateError(d.name, err)
		}
		for _, item := range items {
			if isFinderJunk(item.Name) {
				continue
			}
			d.entries = append(d.entries, staticFileInfo{
				name:    item.Name,
				size:    item.Size,
				mode:    fileMode(item.IsDir),
				modTime: item.ModTime,
				isDir:   item.IsDir,
			})
		}
		d.loaded = true
	}

	if count <= 0 {
		result := d.entries[d.offset:]
		d.offset = len(d.entries)
		return result, nil
	}
	if d.offset >= len(d.entries) {
		return nil, io.EOF
	}
	end := d.offset + count
	if end > len(d.entries) {
		end = len(d.entries)
	}
	result := d.entries[d.offset:end]
	d.offset = end
	return result, nil
}

// uploadFile 把 WebDAV PUT 的写入接到 fsguard.Upload 的临时 .part 文件，
// Close 时再按 overwrite 策略提交为正式文件。
type uploadFile struct {
	upload *fsguard.Upload
	name   string
	ctx    context.Context
	closed bool
	err    error
}

func (f *uploadFile) Read(_ []byte) (int, error) {
	return 0, &os.PathError{Op: "read", Path: f.name, Err: os.ErrInvalid}
}

func (f *uploadFile) ReadAt(_ []byte, _ int64) (int, error) {
	return 0, &os.PathError{Op: "read", Path: f.name, Err: os.ErrInvalid}
}

func (f *uploadFile) Write(p []byte) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	n, err := f.upload.Write(p)
	if err != nil {
		f.err = err
	}
	return n, err
}

func (f *uploadFile) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekCurrent && offset == int64(f.upload.Size()) {
		return offset, nil
	}
	return 0, &os.PathError{Op: "seek", Path: f.name, Err: errors.New("不支持定位写入")}
}

func (f *uploadFile) Readdir(_ int) ([]os.FileInfo, error) {
	return nil, &os.PathError{Op: "readdir", Path: f.name, Err: os.ErrInvalid}
}

func (f *uploadFile) Stat() (os.FileInfo, error) {
	return staticFileInfo{
		name:    f.name,
		size:    f.upload.Size(),
		mode:    0o644,
		modTime: time.Now(),
	}, nil
}

func (f *uploadFile) Close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	if f.err != nil {
		f.upload.Abort()
		return f.err
	}
	// 客户端中途断开时请求上下文会被取消，此时不能把半截文件提交为正式文件。
	if f.ctx != nil && f.ctx.Err() != nil {
		f.upload.Abort()
		return f.ctx.Err()
	}
	_, err := f.upload.Commit()
	return err
}

// discardFile 接受并丢弃写入，用于访达的 ._ 和 .DS_Store 文件。
type discardFile struct {
	name   string
	size   int64
	closed bool
}

func (f *discardFile) Read(_ []byte) (int, error)            { return 0, io.EOF }
func (f *discardFile) ReadAt(_ []byte, _ int64) (int, error) { return 0, io.EOF }
func (f *discardFile) Write(p []byte) (int, error) {
	if f.closed {
		return 0, os.ErrClosed
	}
	f.size += int64(len(p))
	return len(p), nil
}
func (f *discardFile) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekStart {
		return offset, nil
	}
	if whence == io.SeekCurrent {
		return f.size + offset, nil
	}
	return 0, os.ErrInvalid
}
func (f *discardFile) Readdir(_ int) ([]os.FileInfo, error) { return nil, os.ErrInvalid }
func (f *discardFile) Stat() (os.FileInfo, error) {
	return staticFileInfo{name: f.name, size: f.size, mode: 0o600, modTime: time.Now()}, nil
}
func (f *discardFile) Close() error { f.closed = true; return nil }

type staticFileInfo struct {
	name    string
	size    int64
	mode    os.FileMode
	modTime time.Time
	isDir   bool
}

func (i staticFileInfo) Name() string       { return i.name }
func (i staticFileInfo) Size() int64        { return i.size }
func (i staticFileInfo) Mode() os.FileMode  { return i.mode }
func (i staticFileInfo) ModTime() time.Time { return i.modTime }
func (i staticFileInfo) IsDir() bool        { return i.isDir }
func (i staticFileInfo) Sys() any           { return nil }

func isWriteFlag(flag int) bool {
	return flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
}

func fileMode(isDir bool) os.FileMode {
	if isDir {
		return os.ModeDir | 0o755
	}
	return 0o644
}

func isFinderJunk(name string) bool {
	return name == ".DS_Store" || strings.HasPrefix(name, "._")
}

// relPath 把 WebDAV 的绝对 URL 路径转换为 fsguard 的相对路径。
// 不在这里做 path.Clean，让 fsguard 亲自拒绝包含 ".." 的路径。
func relPath(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", &fsguard.Error{Code: fsguard.CodeInvalidName, Message: "路径包含非法字符"}
	}
	rel := strings.TrimPrefix(name, "/")
	if rel == "" {
		return "", nil
	}
	return rel, nil
}

// translateError 把 fsguard 错误转换为标准 os 错误，webdav.Handler 依赖
// os.IsNotExist / os.IsExist 判断 MOVE、PUT 等操作的结果。
func translateError(name string, err error) error {
	if err == nil {
		return nil
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return err
	}
	guardErr := fsguard.AsError(err)
	switch guardErr.Code {
	case fsguard.CodeNotFound:
		return &os.PathError{Op: "stat", Path: name, Err: os.ErrNotExist}
	case fsguard.CodeExists:
		return &os.PathError{Op: "stat", Path: name, Err: os.ErrExist}
	case fsguard.CodePermissionDenied, fsguard.CodeOutsideShare:
		return &os.PathError{Op: "stat", Path: name, Err: os.ErrPermission}
	case fsguard.CodeInvalidName:
		return &os.PathError{Op: "stat", Path: name, Err: os.ErrInvalid}
	default:
		return errors.New(guardErr.Message)
	}
}
