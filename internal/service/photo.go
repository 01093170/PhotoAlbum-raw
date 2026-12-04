package service

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	imgpkg "photoalbum/internal/image"
	"photoalbum/internal/storage"
)

// PhotoService 图片业务逻辑
type PhotoService struct {
	repo          storage.Repository
	storagePath   string
	syncThumbnail bool // 测试用：同步生成缩略图
}

// NewPhotoService 创建图片服务
func NewPhotoService(repo storage.Repository, storagePath string) *PhotoService {
	return &PhotoService{
		repo:        repo,
		storagePath: storagePath,
	}
}

// newPhotoServiceSync 创建同步模式图片服务（仅用于测试）
func newPhotoServiceSync(repo storage.Repository, storagePath string) *PhotoService {
	return &PhotoService{
		repo:          repo,
		storagePath:   storagePath,
		syncThumbnail: true,
	}
}

// UploadInput 上传图片的输入参数
type UploadInput struct {
	Reader       io.ReadSeeker
	OriginalName string
	// RelPath 是前端传入的原始相对路径（含文件名），用于还原文件夹结构。
	// 为空时按旧版逻辑存成扁平的 UUID 文件名。
	RelPath      string
	Size         int64
	UploadedBy   int64
	FileModTime  time.Time // 文件修改时间，作为 EXIF 缺失时的后备
}

// UploadResult 上传结果
type UploadResult struct {
	Photo *storage.Photo
}

// Upload 处理图片上传：提取元数据、存储文件、写数据库
func (s *PhotoService) Upload(input UploadInput) (*UploadResult, error) {
	// 1. 提取图片元数据（EXIF、尺寸、类型）
	fallbackTime := input.FileModTime
	if fallbackTime.IsZero() {
		fallbackTime = time.Now()
	}

	meta, err := imgpkg.ExtractMeta(input.Reader, input.OriginalName, fallbackTime)
	if err != nil {
		return nil, fmt.Errorf("解析图片失败: %w", err)
	}

	// 2. 生成 UUID 文件名（内部标识，缩略图/预览图仍按它命名）
	photoUUID := uuid.New().String()

	// 3. 决定落盘位置：有原始相对路径就还原文件夹结构，否则退回旧版扁平存储
	relPath := NormalizeUploadRelPath(input.RelPath, input.OriginalName)
	var destPath string
	if relPath != "" {
		destPath = EnsureUniquePath(ResolveLibraryPath(s.storagePath, relPath))
		if actual, relErr := filepath.Rel(LibraryRoot(s.storagePath), destPath); relErr == nil {
			relPath = filepath.ToSlash(actual)
		}
	} else {
		ext := filepath.Ext(input.OriginalName)
		destPath = filepath.Join(s.storagePath, photoUUID+ext)
	}

	// 4. 重置读取位置，写入磁盘
	if _, err := input.Reader.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("seek 失败: %w", err)
	}

	if err := writeFile(destPath, input.Reader); err != nil {
		return nil, fmt.Errorf("保存图片文件失败: %w", err)
	}

	// 5. 写数据库
	photo := &storage.Photo{
		UUID:         photoUUID,
		OriginalName: input.OriginalName,
		RelPath:      relPath,
		MediaKind:    storage.MediaKindImage,
		MimeType:     meta.MimeType,
		Size:         input.Size,
		Width:        meta.Width,
		Height:       meta.Height,
		DurationMS:   0,
		TakenAt:      meta.TakenAt,
		UploadedAt:   time.Now(),
		UploadedBy:   input.UploadedBy,
	}

	if err := s.repo.SavePhoto(photo); err != nil {
		// 数据库写入失败，清理已写入的文件
		os.Remove(destPath)
		return nil, fmt.Errorf("保存图片记录失败: %w", err)
	}

	// 5. 生成缩略图（生产环境异步，测试环境同步）
	if s.syncThumbnail {
		s.generateThumbnail(photo, destPath, meta.MimeType)
	} else {
		go s.generateThumbnail(photo, destPath, meta.MimeType)
	}

	// 6. 对于 ARW 格式，额外提取内嵌 JPEG 预览图供灯箱浏览
	if meta.MimeType == "image/x-sony-arw" {
		if s.syncThumbnail {
			s.generateARWPreview(photo, destPath)
		} else {
			go s.generateARWPreview(photo, destPath)
		}
	}

	return &UploadResult{Photo: photo}, nil
}

// generateThumbnail 生成缩略图（在后台 goroutine 中调用）
func (s *PhotoService) generateThumbnail(photo *storage.Photo, srcPath string, mimeType string) {
	thumbPath := s.ThumbnailPath(photo)

	f, err := os.Open(srcPath)
	if err != nil {
		return
	}
	defer f.Close()

	imgpkg.GenerateThumbnail(f, mimeType, thumbPath) //nolint:errcheck
}

// generateARWPreview 从 ARW 文件中提取内嵌的 JPEG 预览图，供灯箱浏览
func (s *PhotoService) generateARWPreview(photo *storage.Photo, srcPath string) {
	previewPath := s.ViewablePath(photo)

	f, err := os.Open(srcPath)
	if err != nil {
		return
	}
	defer f.Close()

	imgpkg.ExtractARWPreview(f, previewPath) //nolint:errcheck
}

// PhotoPath 返回图片原图的磁盘路径
func (s *PhotoService) PhotoPath(photo *storage.Photo) string {
	if photo.RelPath != "" {
		return ResolveLibraryPath(s.storagePath, photo.RelPath)
	}
	ext := filepath.Ext(photo.OriginalName)
	return filepath.Join(s.storagePath, photo.UUID+ext)
}

// NormalizeUploadRelPath 把前端传入的相对路径整理成「目录 + 原始文件名」的规范路径。
// 返回空字符串表示没有可用目录信息，调用方应回退到旧的扁平存储。
func NormalizeUploadRelPath(rawRel, originalName string) string {
	rel := SanitizeRelPath(rawRel)
	if rel == "" {
		return ""
	}
	name := SanitizeRelPath(originalName)
	if name == "" {
		return rel
	}
	base := rel
	if idx := strings.LastIndex(rel, "/"); idx >= 0 {
		base = rel[idx+1:]
	}
	if base == name {
		return rel
	}
	return rel + "/" + name
}

// ViewablePath 返回可用于浏览器浏览的图片路径
// 对于 ARW 格式，返回提取出的 JPEG 预览图路径
func (s *PhotoService) ViewablePath(photo *storage.Photo) string {
	return filepath.Join(s.storagePath, ".previews", photo.UUID+".jpg")
}

// ThumbnailPath 返回图片缩略图的磁盘路径
func (s *PhotoService) ThumbnailPath(photo *storage.Photo) string {
	ext := filepath.Ext(photo.OriginalName)
	return filepath.Join(s.storagePath, ".thumbnails", photo.UUID+ext)
}

// writeFile 将 reader 内容写入目标路径，目标目录若不存在则自动创建
func writeFile(destPath string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return err
	}
	f, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, r)
	return err
}
