package fsguard

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func newTestGuard(t *testing.T) (*Guard, string) {
	t.Helper()
	root := t.TempDir()
	guard, err := New(root)
	if err != nil {
		t.Fatalf("创建 Guard 失败: %v", err)
	}
	return guard, root
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustUpload(t *testing.T, guard *Guard, relPath, content string, policy ConflictPolicy) string {
	t.Helper()
	upload, err := guard.CreateUpload(relPath, policy)
	if err != nil {
		t.Fatalf("创建上传失败: %v", err)
	}
	if _, err := upload.Write([]byte(content)); err != nil {
		upload.Abort()
		t.Fatalf("写入上传失败: %v", err)
	}
	name, err := upload.Commit()
	if err != nil {
		t.Fatalf("提交上传失败: %v", err)
	}
	return name
}

func TestNormalFileOperations(t *testing.T) {
	guard, root := newTestGuard(t)

	if err := guard.Mkdir("文档"); err != nil {
		t.Fatalf("创建文件夹失败: %v", err)
	}
	if name := mustUpload(t, guard, "文档/说明.txt", "你好 InnerShare", ConflictFail); name != "说明.txt" {
		t.Fatalf("提交后的名称不正确: %s", name)
	}

	entries, err := guard.List("/")
	if err != nil {
		t.Fatalf("列出根目录失败: %v", err)
	}
	if len(entries) != 1 || !entries[0].IsDir || entries[0].Name != "文档" {
		t.Fatalf("根目录列表不正确: %+v", entries)
	}
	childEntries, err := guard.List("文档")
	if err != nil {
		t.Fatalf("列出子目录失败: %v", err)
	}
	if len(childEntries) != 1 || childEntries[0].Name != "说明.txt" || childEntries[0].Size != int64(len("你好 InnerShare")) {
		t.Fatalf("子目录列表不正确: %+v", childEntries)
	}

	info, err := guard.Stat("文档/说明.txt")
	if err != nil {
		t.Fatalf("Stat 失败: %v", err)
	}
	if info.IsDir() {
		t.Fatal("文件不应被识别为文件夹")
	}

	file, err := guard.Open("文档/说明.txt")
	if err != nil {
		t.Fatalf("打开文件失败: %v", err)
	}
	if _, err := file.Seek(3, 0); err != nil {
		file.Close()
		t.Fatalf("随机读取定位失败: %v", err)
	}
	buffer := make([]byte, 3)
	if _, err := file.Read(buffer); err != nil {
		file.Close()
		t.Fatalf("随机读取失败: %v", err)
	}
	file.Close()
	if string(buffer) != "好" {
		t.Fatalf("随机读取内容不正确: %q", string(buffer))
	}

	if err := guard.Rename("文档/说明.txt", "简介.md"); err != nil {
		t.Fatalf("重命名失败: %v", err)
	}
	if _, err := guard.Stat("文档/简介.md"); err != nil {
		t.Fatalf("重命名后的文件不存在: %v", err)
	}

	if err := guard.Remove("文档"); err != nil {
		t.Fatalf("递归删除失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "文档")); !os.IsNotExist(err) {
		t.Fatalf("文件夹应已被删除: %v", err)
	}
}

func TestRejectsTraversal(t *testing.T) {
	guard, root := newTestGuard(t)
	outside := filepath.Join(filepath.Dir(root), "secret.txt")
	mustWrite(t, outside, "secret")
	t.Cleanup(func() { _ = os.Remove(outside) })

	cases := []string{
		"../secret.txt",
		"a/../../secret.txt",
		"./../secret.txt",
		"foo/../..",
	}
	for _, candidate := range cases {
		if _, err := guard.Resolve(candidate); !IsCode(err, CodeOutsideShare) {
			t.Fatalf("%q 应被拒绝为 OUTSIDE_SHARE，实际: %v", candidate, err)
		}
	}
}

func TestRejectsAbsolutePathsAndVolumes(t *testing.T) {
	guard, _ := newTestGuard(t)
	cases := []string{
		"/etc/passwd",
		"/tmp/other",
		`C:\Windows\win.ini`,
		"C:/Windows/win.ini",
		`\\server\share\file`,
	}
	for _, candidate := range cases {
		if _, err := guard.Resolve(candidate); !IsCode(err, CodeOutsideShare) {
			t.Fatalf("%q 应被拒绝为 OUTSIDE_SHARE，实际: %v", candidate, err)
		}
	}
}

func TestRejectsSymlinkEscapingShare(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 创建符号链接通常需要管理员权限")
	}
	guard, root := newTestGuard(t)
	outsideDir := t.TempDir()
	mustWrite(t, filepath.Join(outsideDir, "outside.txt"), "outside")
	if err := os.Symlink(outsideDir, filepath.Join(root, "escape")); err != nil {
		t.Skipf("无法创建符号链接: %v", err)
	}

	if _, err := guard.Resolve("escape/outside.txt"); !IsCode(err, CodeOutsideShare) {
		t.Fatalf("符号链接越界应返回 OUTSIDE_SHARE，实际: %v", err)
	}
	if _, err := guard.Open("escape/outside.txt"); !IsCode(err, CodeOutsideShare) {
		t.Fatalf("通过符号链接打开应返回 OUTSIDE_SHARE，实际: %v", err)
	}
	if _, err := guard.List("escape"); !IsCode(err, CodeOutsideShare) {
		t.Fatalf("通过符号链接列目录应返回 OUTSIDE_SHARE，实际: %v", err)
	}
	if _, err := guard.CreateUpload("escape/new.txt", ConflictFail); !IsCode(err, CodeOutsideShare) {
		t.Fatalf("通过符号链接上传应返回 OUTSIDE_SHARE，实际: %v", err)
	}
	entries, err := guard.List("/")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name == "escape" {
			t.Fatal("越界符号链接不应出现在列表中")
		}
	}

	// 指向共享目录内部的链接仍然可用。
	mustWrite(t, filepath.Join(root, "inside.txt"), "inside")
	if err := os.Symlink(filepath.Join(root, "inside.txt"), filepath.Join(root, "inside-link.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := guard.Open("inside-link.txt"); err != nil {
		t.Fatalf("指向共享目录内部的链接应可用: %v", err)
	}
}

func TestValidateNames(t *testing.T) {
	invalid := []string{
		"",
		".",
		"..",
		"bad/name",
		`bad\name`,
		"bad:name",
		"bad*name",
		"bad?name",
		`bad"name`,
		"bad<name",
		"bad>name",
		"bad|name",
		"trailing ",
		"trailing.",
		"CON",
		"con.txt",
		"PRN.log",
		"AUX",
		"NUL",
		"COM1",
		"com9.txt",
		"LPT1",
		"lpt9.log",
		strings.Repeat("a", 256),
		"bad\x00name",
	}
	for _, name := range invalid {
		if err := ValidateName(name); !IsCode(err, CodeInvalidName) {
			t.Fatalf("%q 应被拒绝为 INVALID_NAME，实际: %v", name, err)
		}
	}
	valid := []string{"说明.txt", "COM10", "LPT0", "a.b.c", ".gitignore", strings.Repeat("a", 255)}
	for _, name := range valid {
		if err := ValidateName(name); err != nil {
			t.Fatalf("%q 应合法: %v", name, err)
		}
	}

	guard, _ := newTestGuard(t)
	if err := guard.Mkdir("CON"); !IsCode(err, CodeInvalidName) {
		t.Fatalf("创建保留名文件夹应被拒绝: %v", err)
	}
	if _, err := guard.CreateUpload("bad/na:me.txt", ConflictFail); !IsCode(err, CodeInvalidName) {
		t.Fatalf("路径中的非法文件名应被拒绝: %v", err)
	}
	if _, err := guard.CreateUpload("正常/不存在/文件.txt", ConflictFail); !IsCode(err, CodeNotFound) {
		t.Fatalf("不存在的上级文件夹应返回 NOT_FOUND: %v", err)
	}
}

func TestUploadConflictPolicies(t *testing.T) {
	guard, root := newTestGuard(t)
	mustWrite(t, filepath.Join(root, "名称.txt"), "original")

	if _, err := guard.CreateUpload("名称.txt", ConflictFail); !IsCode(err, CodeExists) {
		t.Fatalf("fail 策略应返回 EXISTS，实际: %v", err)
	}

	mustUpload(t, guard, "名称.txt", "overwritten", ConflictOverwrite)
	data, err := os.ReadFile(filepath.Join(root, "名称.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "overwritten" {
		t.Fatalf("overwrite 策略内容不正确: %q", data)
	}

	if name := mustUpload(t, guard, "名称.txt", "first copy", ConflictRename); name != "名称 (1).txt" {
		t.Fatalf("第一次 rename 名称不正确: %s", name)
	}
	if name := mustUpload(t, guard, "名称.txt", "second copy", ConflictRename); name != "名称 (2).txt" {
		t.Fatalf("第二次 rename 名称不正确: %s", name)
	}
	if _, err := os.Stat(filepath.Join(root, "名称 (2).txt")); err != nil {
		t.Fatalf("rename 生成的文件不存在: %v", err)
	}

	// 没有同名文件时，rename 策略保持原名称。
	if name := mustUpload(t, guard, "新文件.txt", "new", ConflictRename); name != "新文件.txt" {
		t.Fatalf("无冲突时 rename 不应改名: %s", name)
	}

	// 没有扩展名的文件同样遵守 "名称 (1)" 规则。
	mustWrite(t, filepath.Join(root, "无扩展名"), "x")
	if name := mustUpload(t, guard, "无扩展名", "y", ConflictRename); name != "无扩展名 (1)" {
		t.Fatalf("无扩展名 rename 名称不正确: %s", name)
	}
}

func TestDeleteRootRejected(t *testing.T) {
	guard, _ := newTestGuard(t)
	if err := guard.Remove(""); !IsCode(err, CodeInvalidName) {
		t.Fatalf("删除根目录应被拒绝: %v", err)
	}
	if err := guard.Rename("", "新名字"); !IsCode(err, CodeInvalidName) {
		t.Fatalf("重命名根目录应被拒绝: %v", err)
	}
}

func TestAbortLeavesNoPartFile(t *testing.T) {
	guard, root := newTestGuard(t)
	upload, err := guard.CreateUpload("中断.txt", ConflictFail)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := upload.Write([]byte("partial data")); err != nil {
		t.Fatal(err)
	}
	upload.Abort()
	upload.Abort() // 重复调用应安全

	if _, err := os.Stat(filepath.Join(root, "中断.txt")); !os.IsNotExist(err) {
		t.Fatalf("中止后不应生成目标文件: %v", err)
	}
	err = filepath.WalkDir(root, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if strings.HasSuffix(entry.Name(), ".part") {
			t.Fatalf("中止后不应残留临时文件: %s", current)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestListHidesPartFilesAndCleanStaleParts(t *testing.T) {
	guard, root := newTestGuard(t)

	stale := filepath.Join(root, "旧.part")
	recent := filepath.Join(root, partPrefix+"recent"+partSuffix)
	mustWrite(t, stale, "stale")
	mustWrite(t, recent, "recent")
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	entries, err := guard.List("/")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name, ".part") {
			t.Fatalf("列表不应包含 .part 文件: %s", entry.Name)
		}
	}

	removed, err := guard.CleanStaleParts(24 * time.Hour)
	if err != nil {
		t.Fatalf("清理临时文件失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("应只清理 1 个过期临时文件，实际: %d", removed)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("过期临时文件应已删除")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Fatal("未过期临时文件不应删除")
	}
}

func TestUploadOverwriteDirectoryRejected(t *testing.T) {
	guard, _ := newTestGuard(t)
	if err := guard.Mkdir("文件夹"); err != nil {
		t.Fatal(err)
	}
	if _, err := guard.CreateUpload("文件夹", ConflictOverwrite); !IsCode(err, CodeExists) {
		t.Fatalf("覆盖文件夹应被拒绝: %v", err)
	}
}

func TestNilAndMissingPaths(t *testing.T) {
	guard, _ := newTestGuard(t)
	if _, err := guard.Resolve(""); err != nil {
		t.Fatalf("根目录应能解析: %v", err)
	}
	if _, err := guard.Resolve("/"); err != nil {
		t.Fatalf("根目录写法 / 应能解析: %v", err)
	}
	if _, err := guard.Stat("不存在.txt"); !IsCode(err, CodeNotFound) {
		t.Fatalf("不存在的文件应返回 NOT_FOUND: %v", err)
	}
}

func TestIsIgnoredName(t *testing.T) {
	ignored := []string{
		".DS_Store", ".ds_store", ".DS_STORE", ".Ds_StOrE",
		"._", "._foo", "._DS_Store", "._foo.txt", "._.DS_Store",
	}
	for _, name := range ignored {
		if !IsIgnoredName(name) {
			t.Fatalf("IsIgnoredName(%q) = false, want true", name)
		}
	}
	allowed := []string{"", ".DS_Store ", " .DS_Store", ".DS_Store.bak", "DS_Store", "foo.DS_Store", ".DS_Store2", "DS_Store.txt", "\u200b.DS_Store", ".hidden", "_.foo", "a._foo", "foo._bar"}
	for _, name := range allowed {
		if IsIgnoredName(name) {
			t.Fatalf("IsIgnoredName(%q) = true, want false", name)
		}
	}
}
