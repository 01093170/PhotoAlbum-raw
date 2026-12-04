package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LibraryDirName 是镜像原始文件夹结构的根目录名。
// 位于 storagePath 下，与 .thumbnails / .previews 等内部目录并列，
// 便于局域网共享给 Billfish 等本地素材管理软件直接索引。
const LibraryDirName = "library"

// 路径长度限制，避免触发 Windows 的 MAX_PATH
const (
	maxRelPathDepth        = 12
	maxRelPathSegmentBytes = 180
)

// invalidSegmentChars 是 Windows 文件名中不允许出现的字符
const invalidSegmentChars = `<>:"|?*`

// SanitizeRelPath 清洗前端传入的相对路径（如 "2024旅行/DAY1/DSC0001.ARW"）。
//
// 处理内容：
//   - 反斜杠转正斜杠
//   - 去掉空段、"." 与 ".."（彻底消除目录穿越）
//   - 去掉 Windows 非法字符与控制字符
//   - 去掉段尾的点和空格（Windows 不允许）
//   - 限制层级与单段长度
//
// 返回空字符串表示没有可用路径（调用方应回退到旧版扁平存储）。
func SanitizeRelPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.ReplaceAll(raw, "\\", "/")

	var segs []string
	for _, seg := range strings.Split(raw, "/") {
		seg = cleanPathSegment(seg)
		if seg == "" {
			continue
		}
		segs = append(segs, seg)
		if len(segs) >= maxRelPathDepth {
			break
		}
	}
	return strings.Join(segs, "/")
}

// cleanPathSegment 清洗单个路径段，返回空字符串表示该段应被丢弃
func cleanPathSegment(seg string) string {
	seg = strings.TrimSpace(seg)
	if seg == "" || seg == "." || seg == ".." {
		return ""
	}

	var b strings.Builder
	b.Grow(len(seg))
	for _, r := range seg {
		// 控制字符直接丢弃
		if r < 0x20 || r == 0x7f {
			continue
		}
		if strings.ContainsRune(invalidSegmentChars, r) {
			continue
		}
		b.WriteRune(r)
	}
	seg = b.String()

	// Windows 不允许段尾是空格或点
	seg = strings.TrimRight(seg, " .")
	seg = strings.TrimSpace(seg)
	if seg == "" {
		return ""
	}

	// 限制单段长度（按字节）
	if len(seg) > maxRelPathSegmentBytes {
		ext := filepath.Ext(seg)
		if len(ext) > 20 {
			ext = ""
		}
		keep := maxRelPathSegmentBytes - len(ext)
		if keep < 0 {
			keep = 0
		}
		runes := []rune(seg)
		for len(strings.TrimSuffix(string(runes), ext)) > keep && len(runes) > 1 {
			runes = runes[:len(runes)-1]
		}
		seg = string(runes) + ext
	}
	return seg
}

// LibraryRoot 返回镜像目录的绝对路径
func LibraryRoot(storagePath string) string {
	return filepath.Join(storagePath, LibraryDirName)
}

// ResolveLibraryPath 把相对路径（正斜杠）转成可用的绝对磁盘路径
func ResolveLibraryPath(storagePath, relPath string) string {
	return filepath.Join(LibraryRoot(storagePath), filepath.FromSlash(relPath))
}

// RelPathDir 返回相对路径中的目录部分（正斜杠），没有目录时返回空
func RelPathDir(relPath string) string {
	idx := strings.LastIndex(relPath, "/")
	if idx <= 0 {
		return ""
	}
	return relPath[:idx]
}

// EnsureUniquePath 若目标文件已存在，则在文件名后追加 " (n)" 直到不冲突。
// 只处理同目录内的重名，不会改变目录结构。
func EnsureUniquePath(path string) string {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i < 10000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
	return path
}

// DownloadNameForPhoto 返回下载/打包时使用的文件名。
// 有 rel_path 时保留目录层级与原始文件名，否则退回原始文件名。
func DownloadNameForPhoto(relPath, originalName string) string {
	if relPath != "" {
		return strings.ReplaceAll(relPath, "\\", "/")
	}
	return originalName
}
