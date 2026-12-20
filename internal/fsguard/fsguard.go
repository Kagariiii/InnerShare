// Package fsguard 提供共享文件夹内的安全文件操作。
//
// 所有协议（设备通道、HTTP、WebDAV、SFTP）都必须通过本包访问共享文件，
// 不允许自行拼接路径后直接调用 os 包。安全规则：
//   - 请求路径必须是相对于共享根目录、以 "/" 分隔的相对路径；
//   - 拒绝含 ".."、空字节、绝对路径或盘符的输入；
//   - 路径拼接后解析符号链接，结果仍必须位于共享根目录内；
//   - 不能删除或重命名共享根目录本身；
//   - 新建/重命名/上传时检查跨平台文件名规则（Windows 保留名等）。
//
// 上传先写入同目录的 .innershare-upload-<随机>.part 临时文件，
// Commit 时再按 fail / overwrite / rename 策略改名为目标文件，Abort 删除临时文件。
// 列表结果永远不包含 .part 临时文件。
package fsguard

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// 错误码与《InnerShare 开发蓝图》第二部分第 3 节保持一致。
const (
	CodeAuthFailed       = "AUTH_FAILED"
	CodeLocked           = "LOCKED"
	CodeNotFound         = "NOT_FOUND"
	CodeExists           = "EXISTS"
	CodeInvalidName      = "INVALID_NAME"
	CodeOutsideShare     = "OUTSIDE_SHARE"
	CodeNoSpace          = "NO_SPACE"
	CodePermissionDenied = "PERMISSION_DENIED"
	CodeShareDisabled    = "SHARE_DISABLED"
	CodeInternal         = "INTERNAL"
)

// partPrefix 和 partSuffix 用于识别上传临时文件。
const (
	partPrefix    = ".innershare-upload-"
	partSuffix    = ".part"
	stalePartAge  = 24 * time.Hour
	maxNameLength = 255
)

// Error 是带错误码的文件操作错误。错误码供协议层直接写入 JSON 响应。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func newError(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// ErrorCode 返回错误的蓝图错误码；非本包错误按系统错误映射。
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	return AsError(err).Code
}

// IsCode 判断错误是否对应指定错误码。
func IsCode(err error, code string) bool {
	return ErrorCode(err) == code
}

// AsError 把任意错误转换为带错误码的 *Error。
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var target *Error
	if errors.As(err, &target) {
		return target
	}
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return newError(CodeNoSpace, "磁盘空间不足，无法完成操作")
	case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		return newError(CodePermissionDenied, "没有权限访问该项目")
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOENT):
		return newError(CodeNotFound, "文件或文件夹不存在")
	case errors.Is(err, os.ErrExist), errors.Is(err, syscall.EEXIST):
		return newError(CodeExists, "已存在同名项目")
	case errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.EINVAL):
		return newError(CodeInvalidName, "文件名或路径不合法")
	default:
		return newError(CodeInternal, "操作失败，请稍后重试")
	}
}

// Entry 是目录列表中的一项。ModTime 使用 RFC3339 JSON 时间。
type Entry struct {
	Name    string    `json:"name"`
	IsDir   bool      `json:"isDir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// Guard 把一次共享会话限制在一个已经解析过符号链接的根目录内。
type Guard struct {
	root string
}

// New 创建 Guard。root 必须存在并且是文件夹。
func New(root string) (*Guard, error) {
	if strings.TrimSpace(root) == "" {
		return nil, newError(CodeNotFound, "共享文件夹不存在")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, newError(CodeInvalidName, "共享文件夹路径无效")
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, newError(CodeNotFound, "共享文件夹不存在")
		}
		return nil, AsError(err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, AsError(err)
	}
	if !info.IsDir() {
		return nil, newError(CodeInvalidName, "共享路径必须是文件夹")
	}
	return &Guard{root: filepath.Clean(resolved)}, nil
}

// Root 返回解析符号链接后的共享根目录。
func (g *Guard) Root() string { return g.root }

// Resolve 把相对路径解析为共享根目录内的绝对路径。
//
// 允许的根目录写法："", "." 或 "/"。其他以 "/" 开头的输入视为绝对路径并拒绝。
func (g *Guard) Resolve(relPath string) (string, error) {
	return g.resolve(relPath, false)
}

func (g *Guard) resolve(relPath string, allowMissing bool) (string, error) {
	clean, err := cleanRelative(relPath)
	if err != nil {
		return "", err
	}
	candidate := g.root
	if clean != "" {
		candidate = filepath.Join(g.root, filepath.FromSlash(clean))
	}
	if !within(g.root, candidate) {
		return "", newError(CodeOutsideShare, "路径超出共享文件夹范围")
	}

	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if !allowMissing {
				return "", newError(CodeNotFound, "文件或文件夹不存在")
			}
			// 目标尚不存在：解析父目录，确保父目录本身没有通过符号链接跳出共享根目录。
			parent := filepath.Dir(candidate)
			resolvedParent, parentErr := filepath.EvalSymlinks(parent)
			if parentErr != nil {
				if errors.Is(parentErr, os.ErrNotExist) {
					return "", newError(CodeNotFound, "上级文件夹不存在")
				}
				return "", AsError(parentErr)
			}
			if !within(g.root, resolvedParent) {
				return "", newError(CodeOutsideShare, "路径超出共享文件夹范围")
			}
			resolved = filepath.Join(resolvedParent, filepath.Base(candidate))
		} else {
			return "", AsError(err)
		}
	}
	if !within(g.root, resolved) {
		return "", newError(CodeOutsideShare, "路径超出共享文件夹范围")
	}
	return filepath.Clean(resolved), nil
}

// List 返回目录内容。文件夹排在前面，随后按名称排序；.part 临时文件不会出现。
func (g *Guard) List(relPath string) ([]Entry, error) {
	resolved, err := g.Resolve(relPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, AsError(err)
	}
	if !info.IsDir() {
		return nil, newError(CodeInvalidName, "该项目不是文件夹")
	}
	dirEntries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, AsError(err)
	}

	entries := make([]Entry, 0, len(dirEntries))
	for _, item := range dirEntries {
		name := item.Name()
		if isPartFile(name) {
			continue
		}
		entryInfo, infoErr := item.Info()
		if infoErr != nil {
			continue
		}
		// 指向共享根目录之外的符号链接不展示，避免界面引导用户访问不可用项目。
		if entryInfo.Mode()&os.ModeSymlink != 0 {
			target, linkErr := filepath.EvalSymlinks(filepath.Join(resolved, name))
			if linkErr != nil || !within(g.root, target) {
				continue
			}
		}
		entries = append(entries, Entry{
			Name:    name,
			IsDir:   entryInfo.IsDir(),
			Size:    entryInfo.Size(),
			ModTime: entryInfo.ModTime(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		left := strings.ToLower(entries[i].Name)
		right := strings.ToLower(entries[j].Name)
		if left == right {
			return entries[i].Name < entries[j].Name
		}
		return left < right
	})
	return entries, nil
}

// Stat 返回文件或文件夹信息。
func (g *Guard) Stat(relPath string) (os.FileInfo, error) {
	resolved, err := g.Resolve(relPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, AsError(err)
	}
	return info, nil
}

// Open 打开文件用于读取。返回的 *os.File 支持 Seek，供 HTTP Range 使用。
func (g *Guard) Open(relPath string) (*os.File, error) {
	resolved, err := g.Resolve(relPath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, AsError(err)
	}
	if info.IsDir() {
		return nil, newError(CodeInvalidName, "文件夹不能作为文件打开")
	}
	file, err := os.Open(resolved)
	if err != nil {
		return nil, AsError(err)
	}
	return file, nil
}

// ConflictPolicy 是上传遇到同名文件时的处理方式。
type ConflictPolicy string

const (
	ConflictFail      ConflictPolicy = "fail"
	ConflictOverwrite ConflictPolicy = "overwrite"
	ConflictRename    ConflictPolicy = "rename"
)

// ParseConflict 解析上传冲突参数，默认为 fail。
func ParseConflict(value string) (ConflictPolicy, error) {
	switch ConflictPolicy(strings.ToLower(strings.TrimSpace(value))) {
	case "", ConflictFail:
		return ConflictFail, nil
	case ConflictOverwrite:
		return ConflictOverwrite, nil
	case ConflictRename:
		return ConflictRename, nil
	default:
		return "", newError(CodeInvalidName, "冲突处理方式必须是 fail、overwrite 或 rename")
	}
}

// Upload 是一次上传会话。写入的是临时 .part 文件，Commit 后才对共享目录可见。
type Upload struct {
	guard    *Guard
	dir      string
	name     string
	tempPath string
	file     *os.File
	policy   ConflictPolicy
	written  int64
	done     bool
}

// CreateUpload 创建上传会话。relPath 是目标文件的完整相对路径。
func (g *Guard) CreateUpload(relPath string, policy ConflictPolicy) (*Upload, error) {
	if policy != ConflictFail && policy != ConflictOverwrite && policy != ConflictRename {
		return nil, newError(CodeInvalidName, "未知的冲突处理方式")
	}
	dir, name, err := g.targetParent(relPath)
	if err != nil {
		return nil, err
	}
	target := filepath.Join(dir, name)

	exists, existingErr := g.checkExistingTarget(target)
	if existingErr != nil {
		return nil, existingErr
	}
	switch policy {
	case ConflictFail:
		if exists {
			return nil, newError(CodeExists, "已存在同名项目")
		}
	case ConflictOverwrite:
		if exists {
			info, statErr := os.Stat(target)
			if statErr == nil && info.IsDir() {
				return nil, newError(CodeExists, "已存在同名文件夹，无法覆盖")
			}
		}
	case ConflictRename:
		// 最终名称在 Commit 时再计算，尽量缩短同名占用窗口。
	}

	file, err := os.CreateTemp(dir, partPrefix+"*"+partSuffix)
	if err != nil {
		return nil, AsError(err)
	}
	_ = file.Chmod(0o644)
	upload := &Upload{
		guard:    g,
		dir:      dir,
		name:     name,
		tempPath: file.Name(),
		file:     file,
		policy:   policy,
	}
	// 再确认一次父目录仍在共享根目录内（防止临时文件创建期间目录被替换）。
	if !within(g.root, upload.tempPath) {
		_ = file.Close()
		_ = os.Remove(upload.tempPath)
		return nil, newError(CodeOutsideShare, "路径超出共享文件夹范围")
	}
	return upload, nil
}

// Write 实现 io.Writer，写入临时文件。
func (u *Upload) Write(p []byte) (int, error) {
	if u.done {
		return 0, newError(CodeInternal, "上传已经结束")
	}
	n, err := u.file.Write(p)
	u.written += int64(n)
	if err != nil {
		return n, AsError(err)
	}
	return n, nil
}

// WriteAt 实现 io.WriterAt 语义，供 SFTP 按偏移写入。
// 目标始终是临时 .part 文件，提交规则与 Write 相同。
func (u *Upload) WriteAt(p []byte, offset int64) (int, error) {
	if u.done {
		return 0, newError(CodeInternal, "上传已经结束")
	}
	if offset < 0 {
		return 0, newError(CodeInvalidName, "写入位置不合法")
	}
	n, err := u.file.WriteAt(p, offset)
	if written := offset + int64(n); written > u.written {
		u.written = written
	}
	if err != nil {
		return n, AsError(err)
	}
	return n, nil
}

// Size 返回已写入的字节数。
func (u *Upload) Size() int64 { return u.written }

// Commit 关闭临时文件并改名为目标文件，返回最终文件名。
func (u *Upload) Commit() (string, error) {
	if u.done {
		return "", newError(CodeInternal, "上传已经结束")
	}
	u.done = true
	if err := u.file.Sync(); err != nil {
		_ = u.file.Close()
		_ = os.Remove(u.tempPath)
		return "", AsError(err)
	}
	if err := u.file.Close(); err != nil {
		_ = os.Remove(u.tempPath)
		return "", AsError(err)
	}

	finalName, finalPath, err := u.finalTarget()
	if err != nil {
		_ = os.Remove(u.tempPath)
		return "", err
	}
	if !within(u.guard.root, finalPath) {
		_ = os.Remove(u.tempPath)
		return "", newError(CodeOutsideShare, "路径超出共享文件夹范围")
	}

	if err := os.Rename(u.tempPath, finalPath); err != nil {
		if u.policy == ConflictOverwrite {
			// Windows 上 os.Rename 不能覆盖已存在的文件，先删除再重试。
			if removeErr := os.Remove(finalPath); removeErr == nil {
				if retryErr := os.Rename(u.tempPath, finalPath); retryErr == nil {
					return finalName, nil
				} else {
					err = retryErr
				}
			}
		}
		_ = os.Remove(u.tempPath)
		return "", AsError(err)
	}
	return finalName, nil
}

// Abort 关闭并删除临时文件。可以重复调用。
func (u *Upload) Abort() {
	if u.done {
		return
	}
	u.done = true
	if u.file != nil {
		_ = u.file.Close()
	}
	_ = os.Remove(u.tempPath)
}

// finalTarget 根据冲突策略计算最终路径。
func (u *Upload) finalTarget() (name string, fullPath string, err error) {
	target := filepath.Join(u.dir, u.name)
	exists, err := u.guard.checkExistingTarget(target)
	if err != nil {
		return "", "", err
	}
	switch u.policy {
	case ConflictFail:
		if exists {
			return "", "", newError(CodeExists, "已存在同名项目")
		}
		return u.name, target, nil
	case ConflictOverwrite:
		return u.name, target, nil
	case ConflictRename:
		if !exists {
			return u.name, target, nil
		}
		for index := 1; ; index++ {
			candidate := filepath.Join(u.dir, numberedName(u.name, index))
			candidateExists, candidateErr := u.guard.checkExistingTarget(candidate)
			if candidateErr != nil {
				return "", "", candidateErr
			}
			if !candidateExists {
				return filepath.Base(candidate), candidate, nil
			}
			if index > 10000 {
				return "", "", newError(CodeExists, "同名文件过多，请先整理文件夹")
			}
		}
	default:
		return "", "", newError(CodeInternal, "未知的冲突处理方式")
	}
}

// checkExistingTarget 检查目标是否存在，并拒绝通过符号链接指向共享根目录外的目标。
func (g *Guard) checkExistingTarget(target string) (bool, error) {
	if !within(g.root, target) {
		return false, newError(CodeOutsideShare, "路径超出共享文件夹范围")
	}
	lstat, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, AsError(err)
	}
	if lstat.Mode()&os.ModeSymlink != 0 {
		resolved, linkErr := filepath.EvalSymlinks(target)
		if linkErr != nil {
			// 断开的符号链接：覆盖操作会替换链接本身，视为存在即可。
			return true, nil
		}
		if !within(g.root, resolved) {
			return true, newError(CodeOutsideShare, "路径超出共享文件夹范围")
		}
	}
	return true, nil
}

// Mkdir 在共享目录内创建单个文件夹。
func (g *Guard) Mkdir(relPath string) error {
	dir, name, err := g.targetParent(relPath)
	if err != nil {
		return err
	}
	target := filepath.Join(dir, name)
	exists, err := g.checkExistingTarget(target)
	if err != nil {
		return err
	}
	if exists {
		return newError(CodeExists, "已存在同名项目")
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		return AsError(err)
	}
	return nil
}

// Rename 在同一个文件夹内重命名项目。newName 只能是名称，不能包含路径。
func (g *Guard) Rename(relPath, newName string) error {
	source, err := g.Resolve(relPath)
	if err != nil {
		return err
	}
	if samePath(source, g.root) {
		return newError(CodeInvalidName, "不能重命名共享根目录")
	}
	if err := ValidateName(newName); err != nil {
		return err
	}
	target := filepath.Join(filepath.Dir(source), newName)
	if !within(g.root, target) {
		return newError(CodeOutsideShare, "路径超出共享文件夹范围")
	}
	exists, err := g.checkExistingTarget(target)
	if err != nil {
		return err
	}
	if exists {
		if samePath(source, target) {
			return nil
		}
		return newError(CodeExists, "已存在同名项目")
	}
	if err := os.Rename(source, target); err != nil {
		return AsError(err)
	}
	return nil
}

// Move 把项目移动到共享目录内的另一个路径。overwrite 为 true 时允许覆盖
// 已存在的文件（供 SFTP 的 POSIX rename 使用）；目标文件夹不会被覆盖。
func (g *Guard) Move(relPath, destRelPath string, overwrite bool) error {
	source, err := g.Resolve(relPath)
	if err != nil {
		return err
	}
	if samePath(source, g.root) {
		return newError(CodeInvalidName, "不能移动共享根目录")
	}
	destDir, destName, err := g.targetParent(destRelPath)
	if err != nil {
		return err
	}
	target := filepath.Join(destDir, destName)
	if samePath(source, target) {
		return nil
	}
	exists, err := g.checkExistingTarget(target)
	if err != nil {
		return err
	}
	if exists {
		if !overwrite {
			return newError(CodeExists, "已存在同名项目")
		}
		info, statErr := os.Lstat(target)
		if statErr != nil {
			return AsError(statErr)
		}
		if info.IsDir() {
			return newError(CodeExists, "已存在同名文件夹，无法覆盖")
		}
		if removeErr := os.Remove(target); removeErr != nil {
			return AsError(removeErr)
		}
	}
	if err := os.Rename(source, target); err != nil {
		return AsError(err)
	}
	return nil
}

// Remove 删除文件，或递归删除文件夹及其内容。共享根目录永远不能被删除。
func (g *Guard) Remove(relPath string) error {
	resolved, err := g.Resolve(relPath)
	if err != nil {
		return err
	}
	if samePath(resolved, g.root) {
		return newError(CodeInvalidName, "不能删除共享根目录")
	}
	info, err := os.Lstat(resolved)
	if err != nil {
		return AsError(err)
	}
	if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
		if err := os.RemoveAll(resolved); err != nil {
			return AsError(err)
		}
		return nil
	}
	if err := os.Remove(resolved); err != nil {
		return AsError(err)
	}
	return nil
}

// CleanStaleParts 递归清理共享目录内超过 24 小时的 .part 上传临时文件，返回删除数量。
func (g *Guard) CleanStaleParts(maxAge time.Duration) (int, error) {
	if maxAge <= 0 {
		maxAge = stalePartAge
	}
	cutoff := time.Now().Add(-maxAge)
	removed := 0
	err := filepath.WalkDir(g.root, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// 无法访问的子目录跳过，不影响其余清理。
			if current == g.root {
				return walkErr
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if !isPartFile(entry.Name()) {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.ModTime().Before(cutoff) {
			return nil
		}
		if removeErr := os.Remove(current); removeErr == nil {
			removed++
		}
		return nil
	})
	if err != nil {
		return removed, AsError(err)
	}
	return removed, nil
}

// targetParent 校验完整相对路径，并返回已解析的父目录和合法文件名。
func (g *Guard) targetParent(relPath string) (dir string, name string, err error) {
	clean, err := cleanRelative(relPath)
	if err != nil {
		return "", "", err
	}
	if clean == "" {
		return "", "", newError(CodeInvalidName, "不能对共享根目录执行此操作")
	}
	name = path.Base(clean)
	if err := ValidateName(name); err != nil {
		return "", "", err
	}
	parentRel := path.Dir(clean)
	if parentRel == "." {
		parentRel = ""
	}
	dir, err = g.resolve(parentRel, false)
	if err != nil {
		return "", "", err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", "", AsError(err)
	}
	if !info.IsDir() {
		return "", "", newError(CodeInvalidName, "目标位置不是文件夹")
	}
	return dir, name, nil
}

// cleanRelative 校验并规范化相对路径。返回 "" 表示共享根目录。
func cleanRelative(relPath string) (string, error) {
	if strings.ContainsRune(relPath, 0) {
		return "", newError(CodeInvalidName, "路径包含非法字符")
	}
	trimmed := strings.TrimSpace(relPath)
	if trimmed == "" || trimmed == "." || trimmed == "/" {
		return "", nil
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", newError(CodeOutsideShare, "不接受绝对路径")
	}
	if strings.HasPrefix(trimmed, `\\`) || filepath.IsAbs(trimmed) || filepath.VolumeName(trimmed) != "" || looksLikeDrive(trimmed) {
		return "", newError(CodeOutsideShare, "不接受绝对路径或盘符")
	}
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", newError(CodeOutsideShare, "路径超出共享文件夹范围")
		}
		if strings.ContainsAny(part, `\`) {
			return "", newError(CodeInvalidName, "路径分隔符不合法")
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", newError(CodeOutsideShare, "路径超出共享文件夹范围")
	}
	return cleaned, nil
}

func looksLikeDrive(value string) bool {
	if len(value) < 2 || value[1] != ':' {
		return false
	}
	first := value[0]
	if (first < 'a' || first > 'z') && (first < 'A' || first > 'Z') {
		return false
	}
	if len(value) == 2 {
		return true
	}
	// “C:\...” 和 “C:/...” 是盘符路径；像 “a:b” 这样的名称留给
	// ValidateName 报“名称不能包含 :”，对用户更有帮助。
	return value[2] == '/' || value[2] == '\\'
}

// ValidateName 检查单个文件/文件夹名称是否符合跨平台规则。
func ValidateName(name string) error {
	if name == "" {
		return newError(CodeInvalidName, "名称不能为空")
	}
	if name == "." || name == ".." {
		return newError(CodeInvalidName, "名称不能是 . 或 ..")
	}
	if !utf8.ValidString(name) {
		return newError(CodeInvalidName, "名称编码不合法")
	}
	if len(name) > maxNameLength {
		return newError(CodeInvalidName, "名称不能超过 255 个字节")
	}
	for _, char := range name {
		if char < 0x20 || char == 0x7f {
			return newError(CodeInvalidName, "名称不能包含控制字符")
		}
	}
	if strings.ContainsAny(name, `/\:*?"<>|`) {
		return newError(CodeInvalidName, `名称不能包含 / \ : * ? " < > |`)
	}
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return newError(CodeInvalidName, "名称不能以空格或句点结尾")
	}
	if isReservedWindowsName(name) {
		return newError(CodeInvalidName, "该名称是 Windows 保留名称")
	}
	return nil
}

func isReservedWindowsName(name string) bool {
	stem := name
	if index := strings.IndexByte(stem, '.'); index >= 0 {
		stem = stem[:index]
	}
	stem = strings.ToUpper(strings.TrimSpace(stem))
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(stem) == 4 {
		prefix := stem[:3]
		digit := stem[3]
		if digit >= '1' && digit <= '9' && (prefix == "COM" || prefix == "LPT") {
			return true
		}
	}
	return false
}

// numberedName 生成 "名称 (1).扩展名" 形式的候选名称。
func numberedName(name string, index int) string {
	extension := path.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	if stem == "" {
		// .gitignore 这类以点开头的文件没有真正的扩展名。
		stem = name
		extension = ""
	}
	return fmt.Sprintf("%s (%d)%s", stem, index, extension)
}

func isPartFile(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), partSuffix)
}

// IsIgnoredName 判断文件名是否为客户端设置要求忽略的 macOS 隐藏文件：
// .DS_Store（完整名称匹配，不区分大小写）或以 ._ 开头的文件。
func IsIgnoredName(name string) bool {
	return strings.EqualFold(name, ".DS_Store") || strings.HasPrefix(name, "._")
}

// within 判断 child 是否位于 root 内（root 本身算位于其内）。
func within(root, child string) bool {
	if root == "" || child == "" {
		return false
	}
	relative, err := filepath.Rel(root, child)
	if err != nil {
		return false
	}
	if relative == "." {
		return true
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return false
	}
	return !filepath.IsAbs(relative)
}

func samePath(left, right string) bool {
	return filepath.Clean(left) == filepath.Clean(right)
}

// CopyTo 是一个便于测试与调用方使用的辅助方法：把上传内容写入临时文件。
func (u *Upload) CopyTo(reader io.Reader) (int64, error) {
	return io.Copy(u, reader)
}
