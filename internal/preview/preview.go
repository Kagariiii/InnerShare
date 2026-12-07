// Package preview 准备远程文件的预览数据。
//
// 文件内容通过 peer.Client 的 /api/file 接口读取；视频、音频、Office 等
// 类型直接返回“不支持预览”，不会下载文件内容。
package preview

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"path"
	"runtime"
	"strings"
	"unicode/utf8"

	"com.innershare.app/internal/peer"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	// MaxImageSize 是图片预览的大小上限（30 MB）。
	MaxImageSize int64 = 30 << 20

	// MaxTextSize 是 .txt / .md 预览的大小上限（5 MB）。
	MaxTextSize int64 = 5 << 20

	// MaxPDFSize 是 PDF 预览的大小上限（50 MB）。
	MaxPDFSize int64 = 50 << 20

	// MessageTooLarge 是超过大小上限时的提示。
	MessageTooLarge = "文件过大，请下载后查看"

	// MessageUnsupported 是其他类型文件的提示。
	MessageUnsupported = "此类型不支持预览，可以下载后打开"

	encodingUTF8    = "UTF-8"
	encodingGB18030 = "GB18030"
)

// Kind 是预览内容的类型。
type Kind string

const (
	KindImage       Kind = "image"
	KindText        Kind = "text"
	KindMarkdown    Kind = "markdown"
	KindPDF         Kind = "pdf"
	KindUnsupported Kind = "unsupported"
)

// Result 是一次预览准备的结果。
//
// 图片在 DataURL 中返回完整的 data URL；文本和 Markdown 在 Text 中返回
// 解码后的 UTF-8 字符串，Encoding 是识别出的原始编码。大小超限或类型
// 不支持时不会返回内容，而是返回 Message（TooLarge 标记大小超限）。
type Result struct {
	Kind     Kind
	Name     string
	Size     int64
	MimeType string
	DataURL  string
	Text     string
	Encoding string
	Message  string
	TooLarge bool
}

// Downloader 是预览需要的远程文件读取能力。*peer.Client 实现了该接口。
type Downloader interface {
	Download(ctx context.Context, remotePath string, offset int64) (*peer.DownloadStream, error)
}

// Load 读取远程文件并准备预览数据。系统类型由当前运行平台决定。
func Load(ctx context.Context, client Downloader, remotePath string) (Result, error) {
	return LoadForOS(ctx, client, remotePath, runtime.GOOS)
}

// LoadForOS 与 Load 相同；参数保留以便测试按目标系统扩展格式策略。
func LoadForOS(ctx context.Context, client Downloader, remotePath, goos string) (Result, error) {
	if client == nil {
		return Result{}, errors.New("无法连接到设备")
	}
	name := fileName(remotePath)
	kind, mimeType, message := classify(name, goos)
	if kind == KindUnsupported {
		return Result{
			Kind:     KindUnsupported,
			Name:     name,
			Message:  message,
			TooLarge: false,
		}, nil
	}

	limit := MaxTextSize
	if kind == KindImage {
		limit = MaxImageSize
	} else if kind == KindPDF {
		limit = MaxPDFSize
	}

	stream, err := client.Download(ctx, remotePath, 0)
	if err != nil {
		return Result{}, err
	}
	defer stream.Close()

	// Content-Length 已知时先判断，避免把超出上限的大文件读进内存。
	if stream.Total > limit {
		return Result{
			Kind:     kind,
			Name:     name,
			Size:     stream.Total,
			MimeType: mimeType,
			Message:  MessageTooLarge,
			TooLarge: true,
		}, nil
	}

	// 即使服务端没有给出 Content-Length，也最多只读 limit+1 个字节。
	data, err := io.ReadAll(io.LimitReader(stream.Body, limit+1))
	if err != nil {
		return Result{}, fmt.Errorf("读取远程文件失败：%w", err)
	}
	size := stream.Total
	if size < 0 {
		size = int64(len(data))
	}
	if int64(len(data)) > limit {
		return Result{
			Kind:     kind,
			Name:     name,
			Size:     int64(len(data)),
			MimeType: mimeType,
			Message:  MessageTooLarge,
			TooLarge: true,
		}, nil
	}

	result := Result{
		Kind:     kind,
		Name:     name,
		Size:     size,
		MimeType: mimeType,
	}
	if kind == KindImage || kind == KindPDF {
		result.Size = int64(len(data))
		result.DataURL = "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
		return result, nil
	}

	result.Text, result.Encoding = DecodeText(data)
	return result, nil
}

// DecodeText 把文本内容解码为 UTF-8，并返回识别出的编码名称。
//
// 先去掉 UTF-8 BOM 并按 UTF-8 校验；不是有效 UTF-8 时按 GB18030
// （兼容 GBK）解码，避免 Windows 记事本保存的中文文本出现乱码。
func DecodeText(data []byte) (string, string) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(data) {
		return string(data), encodingUTF8
	}

	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(data)
	if err != nil {
		// GBK 文件末尾可能截断多字节字符；保留已解码内容并替换非法字节，
		// 保证返回给前端的一定是合法 UTF-8。
		decoded = []byte(strings.ToValidUTF8(string(decoded), "\uFFFD"))
	}
	return string(decoded), encodingGB18030
}

// classify 根据扩展名判断预览类型和 MIME 类型。
func classify(name, goos string) (Kind, string, string) {
	extension := strings.ToLower(path.Ext(name))
	if len(extension) > 0 {
		extension = extension[1:]
	}
	switch extension {
	case "jpg", "jpeg":
		return KindImage, "image/jpeg", ""
	case "png":
		return KindImage, "image/png", ""
	case "gif":
		return KindImage, "image/gif", ""
	case "webp":
		return KindImage, "image/webp", ""
	case "bmp":
		return KindImage, "image/bmp", ""
	case "svg":
		return KindImage, "image/svg+xml", ""
	case "heic":
		// HEIC 在前端通过 heic2any 解码，不依赖系统 WebView 的原生编解码器。
		return KindImage, "image/heic", ""
	case "pdf":
		return KindPDF, "application/pdf", ""
	case "txt":
		return KindText, "text/plain; charset=utf-8", ""
	case "md", "markdown":
		return KindMarkdown, "text/markdown; charset=utf-8", ""
	default:
		return KindUnsupported, "", MessageUnsupported
	}
}

func fileName(remotePath string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(remotePath), "\\", "/")
	name := path.Base(cleaned)
	if name == "." || name == "/" || name == "" {
		return "文件"
	}
	return name
}
