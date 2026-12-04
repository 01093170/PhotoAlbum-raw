package image

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	ThumbnailLongEdge    = 400
	ARWThumbnailLongEdge = 1600 // ARW 内嵌 JPEG 缩略图通常很小，放大到 1600px 便于灯箱预览
	ARWThumbnailTargetSz  = 512 * 1024 // 目标约 0.5MB
)

// GenerateThumbnail 从 src 读取原图，生成缩略图写入 destPath
// 长边缩放到 ThumbnailLongEdge，保持比例，使用双线性插值
func GenerateThumbnail(src io.ReadSeeker, mimeType string, destPath string) error {
	orientation := 1
	if mimeType == "image/jpeg" {
		if exifData, _, err := parseEXIF(src); err == nil && exifData != nil && exifData.Orientation != 0 {
			orientation = exifData.Orientation
		}
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("seek 失败: %w", err)
		}
	}

	// Sony ARW 格式：从 TIFF 容器中提取内嵌的 JPEG 缩略图
	if mimeType == "image/x-sony-arw" {
		return generateARWThumbnail(src, destPath)
	}

	// 解码原图
	orig, err := decodeImage(src, mimeType)
	if err != nil {
		return fmt.Errorf("解码图片失败: %w", err)
	}
	orig = applyOrientation(orig, orientation)

	// 计算缩略图尺寸
	thumbW, thumbH := calcThumbnailSize(orig.Bounds().Dx(), orig.Bounds().Dy(), ThumbnailLongEdge)

	// 缩放
	thumb := image.NewRGBA(image.Rect(0, 0, thumbW, thumbH))
	draw.BiLinear.Scale(thumb, thumb.Bounds(), orig, orig.Bounds(), draw.Over, nil)

	// 确保目标目录存在
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return fmt.Errorf("创建缩略图目录失败: %w", err)
	}

	// 写入目标文件
	f, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("创建缩略图文件失败: %w", err)
	}
	defer f.Close()

	return encodeImage(f, thumb, mimeType)
}

// generateARWThumbnail 从 Sony ARW 文件生成缩略图
// 从 TIFF 容器中提取内嵌的 JPEG 预览图，解码后放大到 ARWThumbnailLongEdge，
// 再以目标约 0.5MB 的文件大小重新编码为 JPEG 输出
func generateARWThumbnail(src io.ReadSeeker, destPath string) error {
	// 解析 TIFF 头
	header, err := parseTIFFHeader(src)
	if err != nil {
		return fmt.Errorf("解析 TIFF 头失败: %w", err)
	}

	// 重置到开头，让 extractARWMetaV2 从头解析
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek 失败: %w", err)
	}

	// 遍历 IFD 查找 JPEG 缩略图
	raw, err := extractARWMetaV2(src)
	if err != nil {
		return fmt.Errorf("解析 ARW 元数据失败: %w", err)
	}

	if !raw.HasThumbnail || raw.ThumbnailOff == 0 || raw.ThumbnailLen == 0 {
		return fmt.Errorf("ARW 文件中未找到内嵌的 JPEG 缩略图")
	}

	// 提取 JPEG 缩略图数据
	jpegData, err := extractJPEGThumbnail(src, header, raw.ThumbnailOff, raw.ThumbnailLen)
	if err != nil {
		return fmt.Errorf("提取 JPEG 缩略图失败: %w", err)
	}

	// 解码内嵌 JPEG
	orig, err := jpeg.Decode(bytes.NewReader(jpegData))
	if err != nil {
		return fmt.Errorf("解码内嵌 JPEG 缩略图失败: %w", err)
	}

	// 计算缩略图尺寸：长边放到 ARWThumbnailLongEdge（无论原图大小，统一放大）
	thumbW, thumbH := forceResizeToLongEdge(orig.Bounds().Dx(), orig.Bounds().Dy(), ARWThumbnailLongEdge)

	// 缩放（ARW 内嵌 JPEG 通常很小，用 CatmullRom 放大比双线性更锐利）
	thumb := image.NewRGBA(image.Rect(0, 0, thumbW, thumbH))
	draw.CatmullRom.Scale(thumb, thumb.Bounds(), orig, orig.Bounds(), draw.Over, nil)

	// 以目标文件大小编码并写入
	return encodeJPEGToPath(thumb, destPath, ARWThumbnailTargetSz)
}

// encodeJPEGToPath 将图片编码为 JPEG 并写入文件，通过调节质量使文件大小接近 targetSize
func encodeJPEGToPath(img image.Image, destPath string, targetSize int64) error {
	// 确保目标目录存在
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return fmt.Errorf("创建缩略图目录失败: %w", err)
	}

	// 从质量 90 开始，逐步降低直到文件大小 ≤ targetSize
	quality := 90
	var data []byte
	for attempt := 0; attempt < 6; attempt++ {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
			return fmt.Errorf("编码缩略图失败: %w", err)
		}
		data = buf.Bytes()
		if int64(len(data)) <= targetSize {
			break
		}
		quality -= 10
	}

	return os.WriteFile(destPath, data, 0644)
}

func applyOrientation(src image.Image, orientation int) image.Image {
	switch orientation {
	case 2:
		return flipHorizontal(src)
	case 3:
		return rotate180(src)
	case 4:
		return flipVertical(src)
	case 5:
		return rotate90CCW(flipHorizontal(src))
	case 6:
		return rotate90CW(src)
	case 7:
		return rotate90CW(flipHorizontal(src))
	case 8:
		return rotate90CCW(src)
	default:
		return src
	}
}

func rotate90CW(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dy(), b.Dx()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.Set(b.Max.Y-y-1, x, src.At(x, y))
		}
	}
	return dst
}

func rotate90CCW(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dy(), b.Dx()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.Set(y, b.Max.X-x-1, src.At(x, y))
		}
	}
	return dst
}

func rotate180(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.Set(b.Max.X-x-1, b.Max.Y-y-1, src.At(x, y))
		}
	}
	return dst
}

func flipHorizontal(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.Set(b.Max.X-x-1, y, src.At(x, y))
		}
	}
	return dst
}

func flipVertical(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.Set(x, b.Max.Y-y-1, src.At(x, y))
		}
	}
	return dst
}

func colorEqual(a, b color.Color) bool {
	ar, ag, ab, aa := a.RGBA()
	br, bg, bb, ba := b.RGBA()
	return ar == br && ag == bg && ab == bb && aa == ba
}

// calcThumbnailSize 计算缩略图尺寸，长边不超过 maxEdge，保持比例
func calcThumbnailSize(w, h, maxEdge int) (int, int) {
	if w <= maxEdge && h <= maxEdge {
		return w, h
	}
	ratio := float64(maxEdge) / math.Max(float64(w), float64(h))
	return int(math.Round(float64(w) * ratio)), int(math.Round(float64(h) * ratio))
}

// forceResizeToLongEdge 强制将图片缩放到指定长边尺寸，保持比例（用于 ARW 内嵌小图放大）
func forceResizeToLongEdge(w, h, longEdge int) (int, int) {
	ratio := float64(longEdge) / math.Max(float64(w), float64(h))
	return int(math.Round(float64(w) * ratio)), int(math.Round(float64(h) * ratio))
}

// decodeImage 根据 mimeType 解码图片
func decodeImage(r io.Reader, mimeType string) (image.Image, error) {
	switch mimeType {
	case "image/jpeg":
		return jpeg.Decode(r)
	case "image/png":
		return png.Decode(r)
	case "image/gif":
		return gif.Decode(r)
	case "image/webp":
		return webp.Decode(r)
	default:
		img, _, err := image.Decode(r)
		return img, err
	}
}

// encodeImage 根据 mimeType 编码图片到 writer
func encodeImage(w io.Writer, img image.Image, mimeType string) error {
	switch mimeType {
	case "image/png":
		return png.Encode(w, img)
	case "image/gif":
		return gif.Encode(w, img, nil)
	default:
		// JPEG 和 WebP 都输出为 JPEG 缩略图
		return jpeg.Encode(w, img, &jpeg.Options{Quality: 85})
	}
}
