// Package logx 提供写入文件、自动轮转并脱敏的日志。
//
// 日志固定写入配置目录下的 logs/innershare.log：
//   - 单文件最大 5 MB；
//   - 最多保留 5 个文件（1 个当前文件 + 4 个已轮转文件）；
//   - 每条日志写出前都会经过 Sanitize，避免密码、认证头等敏感内容落盘。
//
// 约定：调用方绝不把明文密码、Authorization 头、文件内容传给日志函数。
// Sanitize 是最后一道防线，但它不能替代这一约定。
package logx

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMaxBytes 是单个日志文件的大小上限：5 MB。
	DefaultMaxBytes int64 = 5 * 1024 * 1024
	// DefaultMaxFiles 是日志文件数量上限（含当前文件）。
	DefaultMaxFiles = 5
	logFileName     = "innershare.log"
)

// Options 允许在测试中缩小轮转阈值。
type Options struct {
	MaxBytes int64
	MaxFiles int
}

// Logger 是并发安全的文件日志记录器。
type Logger struct {
	mu       sync.Mutex
	dir      string
	maxBytes int64
	maxFiles int
	file     *os.File
	size     int64
}

// New 在 dir 下创建日志记录器。
func New(dir string) (*Logger, error) {
	return NewWithOptions(dir, Options{})
}

// NewWithOptions 使用自定义轮转参数创建日志记录器。
func NewWithOptions(dir string, options Options) (*Logger, error) {
	if options.MaxBytes <= 0 {
		options.MaxBytes = DefaultMaxBytes
	}
	if options.MaxFiles <= 0 {
		options.MaxFiles = DefaultMaxFiles
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("无法创建日志目录：%w", err)
	}
	logger := &Logger{dir: dir, maxBytes: options.MaxBytes, maxFiles: options.MaxFiles}
	if err := logger.openLocked(); err != nil {
		return nil, err
	}
	return logger, nil
}

// Dir 返回日志目录。
func (l *Logger) Dir() string {
	return l.dir
}

// Path 返回当前日志文件路径。
func (l *Logger) Path() string {
	return filepath.Join(l.dir, logFileName)
}

// Infof 写入一条普通日志。
func (l *Logger) Infof(format string, args ...any) {
	l.write("INFO", format, args...)
}

// Warnf 写入一条警告日志。
func (l *Logger) Warnf(format string, args ...any) {
	l.write("WARN", format, args...)
}

// Errorf 写入一条错误日志。
func (l *Logger) Errorf(format string, args ...any) {
	l.write("ERROR", format, args...)
}

// Close 关闭当前日志文件。
func (l *Logger) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

func (l *Logger) write(level, format string, args ...any) {
	message := Sanitize(fmt.Sprintf(format, args...))
	line := fmt.Sprintf("%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05.000"), level, message)

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		if err := l.openLocked(); err != nil {
			// 日志失败不能影响主功能，退回标准错误输出。
			_, _ = io.WriteString(os.Stderr, line)
			return
		}
	}
	if l.size > 0 && l.size+int64(len(line)) > l.maxBytes {
		if err := l.rotateLocked(); err != nil {
			_, _ = io.WriteString(os.Stderr, line)
			return
		}
	}
	n, err := io.WriteString(l.file, line)
	l.size += int64(n)
	if err != nil {
		_, _ = io.WriteString(os.Stderr, line)
	}
}

func (l *Logger) openLocked() error {
	path := l.Path()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("无法打开日志文件：%w", err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return err
	}
	_ = os.Chmod(path, 0o600)
	l.file = file
	l.size = info.Size()
	return nil
}

func (l *Logger) rotateLocked() error {
	if l.file != nil {
		if err := l.file.Sync(); err != nil {
			_ = l.file.Close()
			l.file = nil
		} else {
			_ = l.file.Close()
			l.file = nil
		}
	}
	stamp := time.Now().Format("20060102-150405.000")
	rotated := filepath.Join(l.dir, fmt.Sprintf("innershare-%s.log", stamp))
	if err := os.Rename(l.Path(), rotated); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := l.openLocked(); err != nil {
		return err
	}
	l.pruneLocked()
	return nil
}

// pruneLocked 只保留最近的 maxFiles-1 个已轮转文件，给当前文件留出位置。
func (l *Logger) pruneLocked() {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	type rotatedFile struct {
		path    string
		modTime time.Time
	}
	var files []rotatedFile
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "innershare-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, rotatedFile{path: filepath.Join(l.dir, name), modTime: info.ModTime()})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.After(files[j].modTime) })

	keep := l.maxFiles - 1
	if keep < 0 {
		keep = 0
	}
	for index := keep; index < len(files); index++ {
		_ = os.Remove(files[index].path)
	}
}

var sensitivePatterns = []*regexp.Regexp{
	// password=xxx / password: xxx / 密码=xxx
	regexp.MustCompile(`(?i)((?:password|passwd|密码)\s*[=:]\s*)[^\s,;]+`),
	// "password":"xxx" 或 "webdavDigestHA1":"xxx"
	regexp.MustCompile(`(?i)("?(?:password|passwordBcrypt|webdavDigestHA1|digestHA1|ha1)"?\s*[=:]\s*)"[^"]*"`),
	// Authorization: Basic xxx / Digest xxx
	regexp.MustCompile(`(?i)(authorization\s*[=:]\s*)(?:basic|digest|bearer)\s+[^\s,;]+`),
}

// Sanitize 对日志文本做最后一道脱敏处理。
// 注意：这是防御性措施，日志调用点仍然禁止主动传入密码或认证头。
func Sanitize(text string) string {
	result := text
	for index, pattern := range sensitivePatterns {
		if index == 1 {
			result = pattern.ReplaceAllString(result, `$1"***"`)
			continue
		}
		result = pattern.ReplaceAllString(result, `$1***`)
	}
	return result
}
