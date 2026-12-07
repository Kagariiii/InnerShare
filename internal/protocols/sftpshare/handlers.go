package sftpshare

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"com.innershare.app/internal/fsguard"
	"com.innershare.app/internal/logx"

	"github.com/pkg/sftp"
)

// handlers 把 SFTP 的读写、目录和文件管理请求全部委托给 fsguard。
// 根目录 "/" 映射为共享文件夹。
type handlers struct {
	guard  *fsguard.Guard
	logger *logx.Logger
	ip     string
}

func (h *handlers) Fileread(r *sftp.Request) (io.ReaderAt, error) {
	rel := sftpRelPath(r.Filepath)
	file, err := h.guard.Open(rel)
	if err != nil {
		h.logOperation("download", rel, err)
		return nil, sftpError(rel, err)
	}
	h.logOperation("download", rel, nil)
	return file, nil
}

func (h *handlers) Filewrite(r *sftp.Request) (io.WriterAt, error) {
	rel := sftpRelPath(r.Filepath)
	if r.Pflags().Append {
		return nil, &os.PathError{Op: "open", Path: r.Filepath, Err: errors.New("不支持追加写入")}
	}
	upload, err := h.guard.CreateUpload(rel, fsguard.ConflictOverwrite)
	if err != nil {
		h.logOperation("upload", rel, err)
		return nil, sftpError(rel, err)
	}
	h.logOperation("upload", rel, nil)
	return &uploadWriter{upload: upload, name: path.Base(rel)}, nil
}

func (h *handlers) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	rel := sftpRelPath(r.Filepath)
	switch r.Method {
	case "List":
		entries, err := h.guard.List(rel)
		if err != nil {
			h.logOperation("list", rel, err)
			return nil, sftpError(rel, err)
		}
		infos := make([]os.FileInfo, 0, len(entries))
		for _, entry := range entries {
			infos = append(infos, sftpFileInfo{
				name:    entry.Name,
				size:    entry.Size,
				mode:    sftpFileMode(entry.IsDir),
				modTime: entry.ModTime,
				isDir:   entry.IsDir,
			})
		}
		h.logOperation("list", rel, nil)
		return listerAt(infos), nil
	case "Stat", "Lstat":
		info, err := h.guard.Stat(rel)
		if err != nil {
			h.logOperation("stat", rel, err)
			return nil, sftpError(rel, err)
		}
		return listerAt([]os.FileInfo{info}), nil
	case "Readlink":
		return nil, &os.PathError{Op: "readlink", Path: r.Filepath, Err: errors.New("不支持读取符号链接")}
	default:
		return nil, &os.PathError{Op: strings.ToLower(r.Method), Path: r.Filepath, Err: errors.New("请求方法不支持")}
	}
}

func (h *handlers) Filecmd(r *sftp.Request) error {
	rel := sftpRelPath(r.Filepath)
	var err error
	switch r.Method {
	case "Mkdir":
		err = h.guard.Mkdir(rel)
		h.logOperation("mkdir", rel, err)
	case "Rmdir", "Remove":
		err = h.guard.Remove(rel)
		h.logOperation("remove", rel, err)
	case "Rename":
		target := sftpRelPath(r.Target)
		err = h.guard.Move(rel, target, false)
		h.logOperation("rename", rel, err)
	case "PosixRename":
		target := sftpRelPath(r.Target)
		err = h.guard.Move(rel, target, true)
		h.logOperation("rename", rel, err)
	case "Setstat":
		// FileZilla 上传后可能设置权限或修改时间。本应用不暴露这些属性，
		// 直接返回成功，避免客户端提示失败。
		return nil
	case "Symlink", "Link":
		return &os.PathError{Op: strings.ToLower(r.Method), Path: r.Filepath, Err: errors.New("不支持创建链接")}
	default:
		return &os.PathError{Op: strings.ToLower(r.Method), Path: r.Filepath, Err: errors.New("请求方法不支持")}
	}
	if err != nil {
		return sftpError(rel, err)
	}
	return nil
}

// RealPath 返回虚拟根目录内的绝对路径，不泄露本机真实路径。
func (h *handlers) RealPath(name string) (string, error) {
	clean := path.Clean("/" + strings.TrimPrefix(name, "/"))
	if clean == "." || clean == "" {
		return "/", nil
	}
	return clean, nil
}

func (h *handlers) logOperation(operation, relPath string, err error) {
	if h.logger == nil {
		return
	}
	if err != nil {
		h.logger.Warnf("SFTP %s %s path=%s 失败：%v", h.ip, operation, displayPath(relPath), err)
		return
	}
	h.logger.Infof("SFTP %s %s path=%s", h.ip, operation, displayPath(relPath))
}

// uploadWriter 把 SFTP 的 WriteAt 接到 fsguard.Upload，Close 时提交正式文件。
type uploadWriter struct {
	upload *fsguard.Upload
	name   string
	closed bool
	err    error
}

func (w *uploadWriter) WriteAt(data []byte, offset int64) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.upload.WriteAt(data, offset)
	if err != nil {
		w.err = err
	}
	return n, err
}

func (w *uploadWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if w.err != nil {
		w.upload.Abort()
		return w.err
	}
	_, err := w.upload.Commit()
	return err
}

// listerAt 实现 sftp.ListerAt，客户端按偏移分批取目录项。
type listerAt []os.FileInfo

func (l listerAt) ListAt(target []os.FileInfo, offset int64) (int, error) {
	if offset >= int64(len(l)) {
		return 0, io.EOF
	}
	n := copy(target, l[offset:])
	if n < len(target) {
		return n, io.EOF
	}
	return n, nil
}

type sftpFileInfo struct {
	name    string
	size    int64
	mode    os.FileMode
	modTime time.Time
	isDir   bool
}

func (i sftpFileInfo) Name() string       { return i.name }
func (i sftpFileInfo) Size() int64        { return i.size }
func (i sftpFileInfo) Mode() os.FileMode  { return i.mode }
func (i sftpFileInfo) ModTime() time.Time { return i.modTime }
func (i sftpFileInfo) IsDir() bool        { return i.isDir }
func (i sftpFileInfo) Sys() any           { return nil }

func sftpFileMode(isDir bool) os.FileMode {
	if isDir {
		return os.ModeDir | 0o755
	}
	return 0o644
}

func sftpRelPath(name string) string {
	rel := strings.TrimPrefix(name, "/")
	if rel == "" {
		return ""
	}
	return rel
}

func displayPath(rel string) string {
	if rel == "" {
		return "/"
	}
	return "/" + strings.TrimPrefix(rel, "/")
}

// sftpError 把 fsguard 错误转换为 os 错误，pkg/sftp 会据此返回
// SSH_FX_NO_SUCH_FILE、SSH_FX_PERMISSION_DENIED 等状态码。
func sftpError(name string, err error) error {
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
		return &os.PathError{Op: "stat", Path: name, Err: fmt.Errorf("%s", guardErr.Message)}
	}
}
