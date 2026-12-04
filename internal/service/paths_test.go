package service

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// --- SanitizeRelPath ---

func TestSanitizeRelPath_Normal(t *testing.T) {
	got := SanitizeRelPath("2024旅行/DAY1/DSC0001.ARW")
	want := "2024旅行/DAY1/DSC0001.ARW"
	if got != want {
		t.Errorf("期望 %q，得到 %q", want, got)
	}
}

func TestSanitizeRelPath_Backslash(t *testing.T) {
	got := SanitizeRelPath(`2024旅行\DAY1\DSC0001.JPG`)
	want := "2024旅行/DAY1/DSC0001.JPG"
	if got != want {
		t.Errorf("反斜杠应转成正斜杠，期望 %q，得到 %q", want, got)
	}
}

func TestSanitizeRelPath_TraversalRemoved(t *testing.T) {
	cases := []string{
		"../../etc/passwd",
		"..\\..\\windows\\system32",
		"a/../../b.jpg",
	}
	for _, in := range cases {
		got := SanitizeRelPath(in)
		if strings.Contains(got, "..") {
			t.Errorf("%q 清洗后仍含 ..，得到 %q", in, got)
		}
		if strings.HasPrefix(got, "/") {
			t.Errorf("%q 清洗后不应是绝对路径，得到 %q", in, got)
		}
	}
}

func TestSanitizeRelPath_InvalidChars(t *testing.T) {
	got := SanitizeRelPath(`a<b>c:d"e|f?g*h/*.jpg`)
	if strings.ContainsAny(got, `<>:"|?*`) {
		t.Errorf("Windows 非法字符应被移除，得到 %q", got)
	}
	if !strings.HasSuffix(got, ".jpg") {
		t.Errorf("扩展名应保留，得到 %q", got)
	}
}

func TestSanitizeRelPath_DepthLimit(t *testing.T) {
	parts := make([]string, 30)
	for i := range parts {
		parts[i] = "d"
	}
	got := SanitizeRelPath(strings.Join(parts, "/"))
	if depth := strings.Count(got, "/") + 1; depth > maxRelPathDepth {
		t.Errorf("层级应被限制在 %d，得到 %d", maxRelPathDepth, depth)
	}
}

func TestSanitizeRelPath_Empty(t *testing.T) {
	for _, in := range []string{"", "   ", "/", "///", ".", ".."} {
		if got := SanitizeRelPath(in); got != "" {
			t.Errorf("%q 应清洗为空，得到 %q", in, got)
		}
	}
}

func TestSanitizeRelPath_TrailingDotAndSpace(t *testing.T) {
	got := SanitizeRelPath("folder /file.jpg ")
	if got != "folder/file.jpg" {
		t.Errorf("段尾空格应被裁剪，得到 %q", got)
	}
	if strings.Contains(got, "folder.") {
		t.Errorf("段尾的点应被裁剪，得到 %q", got)
	}
}

// --- NormalizeUploadRelPath ---

func TestNormalizeUploadRelPath_WithDir(t *testing.T) {
	got := NormalizeUploadRelPath("Trip/DAY1/DSC1.ARW", "DSC1.ARW")
	if got != "Trip/DAY1/DSC1.ARW" {
		t.Errorf("期望 Trip/DAY1/DSC1.ARW，得到 %q", got)
	}
}

func TestNormalizeUploadRelPath_DirOnlyAppendsName(t *testing.T) {
	got := NormalizeUploadRelPath("Trip/DAY1", "DSC1.ARW")
	if got != "Trip/DAY1/DSC1.ARW" {
		t.Errorf("目录末尾应补上文件名，得到 %q", got)
	}
}

func TestNormalizeUploadRelPath_EmptyFallsBack(t *testing.T) {
	if got := NormalizeUploadRelPath("", "DSC1.ARW"); got != "" {
		t.Errorf("没有路径信息时应返回空（走旧版扁平存储），得到 %q", got)
	}
}

// --- DownloadNameForPhoto ---

func TestDownloadNameForPhoto_UsesRelPath(t *testing.T) {
	got := DownloadNameForPhoto("Trip/DAY1/DSC1.ARW", "DSC1.ARW")
	if got != "Trip/DAY1/DSC1.ARW" {
		t.Errorf("下载名应保留目录，得到 %q", got)
	}
}

func TestDownloadNameForPhoto_Legacy(t *testing.T) {
	got := DownloadNameForPhoto("", "DSC1.ARW")
	if got != "DSC1.ARW" {
		t.Errorf("旧版照片应退回原始文件名，得到 %q", got)
	}
}

// --- EnsureUniquePath ---

func TestEnsureUniquePath_NoConflict(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.jpg")
	if got := EnsureUniquePath(p); got != p {
		t.Errorf("无冲突时应原样返回，得到 %q", got)
	}
}

func TestEnsureUniquePath_AddsSuffix(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.jpg")
	if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	got := EnsureUniquePath(p)
	if got == p {
		t.Fatal("重名时应返回新路径")
	}
	if filepath.Base(got) != "a (1).jpg" {
		t.Errorf("期望 a (1).jpg，得到 %q", filepath.Base(got))
	}
}

// --- Upload 按文件夹落盘 ---

func TestUpload_RelPathPreservesFolders(t *testing.T) {
	svc, dir := newTestPhotoService(t)
	data := createJPEGBytes(120, 90)

	result, err := svc.Upload(UploadInput{
		Reader:       bytes.NewReader(data),
		OriginalName: "DSC0001.JPG",
		RelPath:      "2024旅行/DAY1/DSC0001.JPG",
		Size:         int64(len(data)),
		UploadedBy:   1,
		FileModTime:  time.Now(),
	})
	if err != nil {
		t.Fatalf("上传失败: %v", err)
	}

	wantRel := "2024旅行/DAY1/DSC0001.JPG"
	if result.Photo.RelPath != wantRel {
		t.Errorf("RelPath 期望 %q，得到 %q", wantRel, result.Photo.RelPath)
	}

	wantPath := filepath.Join(dir, LibraryDirName, "2024旅行", "DAY1", "DSC0001.JPG")
	if _, err := os.Stat(wantPath); err != nil {
		t.Errorf("文件应按目录结构写入 %s，实际错误: %v", wantPath, err)
	}
	if svc.PhotoPath(result.Photo) != wantPath {
		t.Errorf("PhotoPath 应与落盘路径一致")
	}
}

func TestUpload_RelPathNameConflictKeepsFolder(t *testing.T) {
	svc, dir := newTestPhotoService(t)
	data := createJPEGBytes(80, 60)

	first, err := svc.Upload(UploadInput{
		Reader:       bytes.NewReader(data),
		OriginalName: "a.jpg",
		RelPath:      "Trip/a.jpg",
		Size:         int64(len(data)),
		UploadedBy:   1,
		FileModTime:  time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.Upload(UploadInput{
		Reader:       bytes.NewReader(data),
		OriginalName: "a.jpg",
		RelPath:      "Trip/a.jpg",
		Size:         int64(len(data)),
		UploadedBy:   1,
		FileModTime:  time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}

	if first.Photo.RelPath == second.Photo.RelPath {
		t.Errorf("同名文件应自动改名，两条记录 RelPath 不应相同")
	}
	if second.Photo.RelPath != "Trip/a (1).jpg" {
		t.Errorf("期望 Trip/a (1).jpg，得到 %q", second.Photo.RelPath)
	}
	// 仍应在同一个目录下
	if got := filepath.Dir(filepath.FromSlash(second.Photo.RelPath)); got != "Trip" {
		t.Errorf("改名不应改变目录，得到 %q", got)
	}
	_ = dir
}

func TestUpload_NoRelPathKeepsLegacyLayout(t *testing.T) {
	svc, dir := newTestPhotoService(t)
	data := createJPEGBytes(50, 50)

	result, err := svc.Upload(UploadInput{
		Reader:       bytes.NewReader(data),
		OriginalName: "flat.jpg",
		Size:         int64(len(data)),
		UploadedBy:   1,
		FileModTime:  time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Photo.RelPath != "" {
		t.Errorf("没有相对路径时 RelPath 应为空，得到 %q", result.Photo.RelPath)
	}
	wantPath := filepath.Join(dir, result.Photo.UUID+".jpg")
	if _, err := os.Stat(wantPath); err != nil {
		t.Errorf("旧版扁平存储路径应存在 %s", wantPath)
	}
}
