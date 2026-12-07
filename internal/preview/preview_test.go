package preview

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"com.innershare.app/internal/peer"

	"golang.org/x/text/encoding/simplifiedchinese"
)

type fakeDownloader struct {
	data   []byte
	total  int64
	err    error
	calls  int
	offset int64
}

func (f *fakeDownloader) Download(_ context.Context, _ string, offset int64) (*peer.DownloadStream, error) {
	f.calls++
	f.offset = offset
	if f.err != nil {
		return nil, f.err
	}
	total := f.total
	if total == 0 {
		total = int64(len(f.data))
	}
	return &peer.DownloadStream{
		Body:  io.NopCloser(bytes.NewReader(f.data)),
		Total: total,
	}, nil
}

func TestDecodeTextUTF8Chinese(t *testing.T) {
	input := "第一行：中文 UTF-8\n第二行：没有 BOM"
	text, encoding := DecodeText([]byte(input))
	if text != input {
		t.Fatalf("UTF-8 文本被改变：%q", text)
	}
	if encoding != "UTF-8" {
		t.Fatalf("编码识别错误：%s", encoding)
	}
}

func TestDecodeTextUTF8WithBOM(t *testing.T) {
	input := append([]byte{0xEF, 0xBB, 0xBF}, []byte("带 BOM 的中文")...)
	text, encoding := DecodeText(input)
	if text != "带 BOM 的中文" {
		t.Fatalf("BOM 未正确去掉：%q", text)
	}
	if encoding != "UTF-8" {
		t.Fatalf("编码识别错误：%s", encoding)
	}
}

func TestDecodeTextGBK(t *testing.T) {
	const original = "这是 Windows 记事本保存的 GBK 中文内容：测试、文件、共享。"
	encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(original))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(encoded, []byte(original)) {
		t.Fatal("测试数据应当是 GBK 编码，而不是 UTF-8")
	}

	text, encoding := DecodeText(encoded)
	if text != original {
		t.Fatalf("GBK 解码结果不正确：%q", text)
	}
	if encoding != "GB18030" {
		t.Fatalf("编码识别错误：%s", encoding)
	}
}

func TestDecodeTextInvalidGB18030IsValidUTF8(t *testing.T) {
	// 0xFF 不是合法的 GB18030 字节；解码结果仍必须是合法 UTF-8，
	// 以便前端安全显示。
	text, encoding := DecodeText([]byte{0xFF, 0xFF, 0xFF})
	if encoding != "GB18030" {
		t.Fatalf("编码识别错误：%s", encoding)
	}
	if !utf8Valid(text) {
		t.Fatalf("解码结果不是合法 UTF-8：%q", text)
	}
}

func utf8Valid(value string) bool {
	return strings.ToValidUTF8(value, "") == value
}

func TestLoadImageDataURL(t *testing.T) {
	data := []byte{0x89, 'P', 'N', 'G'}
	fake := &fakeDownloader{data: data}
	result, err := LoadForOS(context.Background(), fake, "/照片/截图.PNG", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindImage || result.MimeType != "image/png" {
		t.Fatalf("图片类型不正确：%+v", result)
	}
	if result.DataURL != "data:image/png;base64,iVBORw==" {
		t.Fatalf("data URL 不正确：%s", result.DataURL)
	}
	if result.Name != "截图.PNG" || result.Size != int64(len(data)) {
		t.Fatalf("图片元数据不正确：%+v", result)
	}
	if fake.calls != 1 {
		t.Fatalf("应下载一次，实际 %d 次", fake.calls)
	}
}

func TestLoadImageMIMETypes(t *testing.T) {
	cases := map[string]string{
		"a.jpg":  "image/jpeg",
		"a.jpeg": "image/jpeg",
		"a.gif":  "image/gif",
		"a.webp": "image/webp",
		"a.bmp":  "image/bmp",
		"a.svg":  "image/svg+xml",
		"a.HEIC": "image/heic",
	}
	for name, expected := range cases {
		fake := &fakeDownloader{data: []byte("x")}
		result, err := LoadForOS(context.Background(), fake, "/"+name, "darwin")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.MimeType != expected {
			t.Fatalf("%s 的 MIME 类型为 %q，期望 %q", name, result.MimeType, expected)
		}
	}
}

func TestLoadHEICOnWindows(t *testing.T) {
	fake := &fakeDownloader{data: []byte("heic")}
	result, err := LoadForOS(context.Background(), fake, "/照片.heic", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindImage || result.MimeType != "image/heic" || !strings.HasPrefix(result.DataURL, "data:image/heic;base64,") {
		t.Fatalf("Windows 上的 HEIC 应返回图片数据：%+v", result)
	}
	if fake.calls != 1 {
		t.Fatalf("HEIC 应下载一次，实际下载 %d 次", fake.calls)
	}
}

func TestLoadPDFDataURL(t *testing.T) {
	data := []byte("%PDF-1.7\nexample")
	fake := &fakeDownloader{data: data}
	result, err := LoadForOS(context.Background(), fake, "/文档.pdf", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindPDF || result.MimeType != "application/pdf" || result.DataURL != "data:application/pdf;base64,JVBERi0xLjcKZXhhbXBsZQ==" {
		t.Fatalf("PDF 预览数据不正确：%+v", result)
	}
	if fake.calls != 1 {
		t.Fatalf("PDF 应下载一次，实际下载 %d 次", fake.calls)
	}
}

func TestLoadPDFTooLarge(t *testing.T) {
	fake := &fakeDownloader{data: []byte("x"), total: MaxPDFSize + 1}
	result, err := LoadForOS(context.Background(), fake, "/大文件.pdf", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindPDF || !result.TooLarge || result.Message != MessageTooLarge || result.DataURL != "" {
		t.Fatalf("超大 PDF 应提示下载后查看：%+v", result)
	}
}

func TestLoadUnsupportedTypeDoesNotDownload(t *testing.T) {
	fake := &fakeDownloader{data: []byte("video")}
	result, err := LoadForOS(context.Background(), fake, "/视频.mp4", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindUnsupported || result.Message != MessageUnsupported {
		t.Fatalf("不支持的类型应返回固定提示：%+v", result)
	}
	if fake.calls != 0 {
		t.Fatalf("不支持的格式不应下载，实际下载 %d 次", fake.calls)
	}
}

func TestLoadImageTooLargeFromContentLength(t *testing.T) {
	fake := &fakeDownloader{data: []byte("x"), total: MaxImageSize + 1}
	result, err := LoadForOS(context.Background(), fake, "/大图.png", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if !result.TooLarge || result.Message != MessageTooLarge {
		t.Fatalf("应返回文件过大提示：%+v", result)
	}
	if result.DataURL != "" {
		t.Fatal("超限图片不应返回 data URL")
	}
}

func TestLoadImageTooLargeWithoutContentLength(t *testing.T) {
	fake := &fakeDownloader{data: bytes.Repeat([]byte("x"), int(MaxImageSize)+1), total: -1}
	result, err := LoadForOS(context.Background(), fake, "/大图.png", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if !result.TooLarge || result.Message != MessageTooLarge {
		t.Fatalf("未知长度但实际超限时应提示文件过大：%+v", result)
	}
}

func TestLoadTextLimit(t *testing.T) {
	fake := &fakeDownloader{data: []byte("x"), total: MaxTextSize + 1}
	result, err := LoadForOS(context.Background(), fake, "/说明.txt", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if !result.TooLarge || result.Message != MessageTooLarge {
		t.Fatalf("文本超限应提示文件过大：%+v", result)
	}

	fake = &fakeDownloader{data: bytes.Repeat([]byte("a"), int(MaxTextSize)+1), total: -1}
	result, err = LoadForOS(context.Background(), fake, "/说明.md", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if !result.TooLarge || result.Message != MessageTooLarge {
		t.Fatalf("未知长度的 Markdown 超限应提示文件过大：%+v", result)
	}
}

func TestLoadTextAndMarkdown(t *testing.T) {
	fake := &fakeDownloader{data: []byte("# 标题\n\n中文内容")}
	result, err := LoadForOS(context.Background(), fake, "/目录/说明.md", "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindMarkdown || result.Text != "# 标题\n\n中文内容" || result.Encoding != "UTF-8" {
		t.Fatalf("Markdown 结果不正确：%+v", result)
	}

	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("GBK 中文"))
	if err != nil {
		t.Fatal(err)
	}
	fake = &fakeDownloader{data: gbk}
	result, err = LoadForOS(context.Background(), fake, "/说明.txt", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if result.Kind != KindText || result.Text != "GBK 中文" || result.Encoding != "GB18030" {
		t.Fatalf("GBK 文本结果不正确：%+v", result)
	}
}

func TestLoadPropagatesDownloadError(t *testing.T) {
	want := errors.New("连接超时")
	fake := &fakeDownloader{err: want}
	_, err := LoadForOS(context.Background(), fake, "/a.png", "darwin")
	if !errors.Is(err, want) {
		t.Fatalf("应返回原始下载错误，实际：%v", err)
	}
}

func TestFileName(t *testing.T) {
	cases := map[string]string{
		"/a/b/说明.txt": "说明.txt",
		"a/b/":        "b",
		"":            "文件",
		"/":           "文件",
		`C:\目录\a.md`:  "a.md",
	}
	for input, expected := range cases {
		if actual := fileName(input); actual != expected {
			t.Fatalf("fileName(%q) = %q，期望 %q", input, actual, expected)
		}
	}
}
