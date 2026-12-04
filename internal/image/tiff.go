package image

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// TIFF 类型常量
const (
	tiffTypeClassic = 42
	tiffTypeBigTIFF  = 43
)

// TIFF 标签常量
const (
	tagImageWidth       = 0x0100
	tagImageLength      = 0x0101
	tagMake             = 0x010F
	tagModel            = 0x0110
	tagOrientation      = 0x0112
	tagDateTime         = 0x0132
	tagExifIFD          = 0x8769
	tagGPSIFD           = 0x8825
	tagJPEGThumbnailOff = 0x0201
	tagJPEGThumbnailLen = 0x0202
)

// TIFF 字段类型大小（字节）
var tiffFieldTypeSize = map[uint16]int{
	1: 1,  // BYTE
	2: 1,  // ASCII
	3: 2,  // SHORT
	4: 4,  // LONG
	5: 8,  // RATIONAL
	6: 1,  // SBYTE
	7: 1,  // UNDEFINED
	8: 2,  // SSHORT
	9: 4,  // SLONG
	10: 8, // SRATIONAL
	11: 4, // FLOAT
	12: 8, // DOUBLE
	13: 4, // IFD
	16: 8, // LONG8 (BigTIFF)
	17: 8, // SLONG8 (BigTIFF)
	18: 8, // IFD8 (BigTIFF)
}

// tiffHeader TIFF 文件头信息
type tiffHeader struct {
	byteOrder binary.ByteOrder
	tiffType  uint16 // 42 = classic, 43 = BigTIFF
	ifdOffset uint64 // 第一个 IFD 的偏移量
}

// tiffIFDEntry IFD 条目
type tiffIFDEntry struct {
	tag   uint16
	dtype uint16
	count uint64
	value uint64 // 对于 classic TIFF：如果数据 <= 4 字节则内联，否则为偏移量
}

// parseTIFFHeader 解析 TIFF 文件头
func parseTIFFHeader(r io.ReadSeeker) (*tiffHeader, error) {
	var buf [16]byte
	if _, err := io.ReadFull(r, buf[:8]); err != nil {
		return nil, fmt.Errorf("读取 TIFF 头部失败: %w", err)
	}

	var byteOrder binary.ByteOrder
	switch string(buf[0:2]) {
	case "II":
		byteOrder = binary.LittleEndian
	case "MM":
		byteOrder = binary.BigEndian
	default:
		return nil, errors.New("无效的 TIFF 字节序标记")
	}

	tiffType := byteOrder.Uint16(buf[2:4])
	if tiffType != tiffTypeClassic && tiffType != tiffTypeBigTIFF {
		return nil, fmt.Errorf("不支持的 TIFF 类型: %d (期望 42 或 43)", tiffType)
	}

	var ifdOffset uint64
	if tiffType == tiffTypeClassic {
		ifdOffset = uint64(byteOrder.Uint32(buf[4:8]))
	} else {
		// BigTIFF: 8 字节偏移量
		if _, err := io.ReadFull(r, buf[0:8]); err != nil {
			return nil, fmt.Errorf("读取 BigTIFF IFD 偏移失败: %w", err)
		}
		ifdOffset = byteOrder.Uint64(buf[0:8])
	}

	return &tiffHeader{
		byteOrder: byteOrder,
		tiffType:  tiffType,
		ifdOffset: ifdOffset,
	}, nil
}

// readIFDEntries 读取指定偏移处的 IFD 条目
func readIFDEntries(r io.ReadSeeker, header *tiffHeader, ifdOffset uint64) ([]tiffIFDEntry, uint64, error) {
	if _, err := r.Seek(int64(ifdOffset), io.SeekStart); err != nil {
		return nil, 0, fmt.Errorf("跳转到 IFD 偏移 %d 失败: %w", ifdOffset, err)
	}

	var count uint64
	if header.tiffType == tiffTypeClassic {
		var countBuf [2]byte
		if _, err := io.ReadFull(r, countBuf[:]); err != nil {
			return nil, 0, fmt.Errorf("读取 IFD 条目数失败: %w", err)
		}
		count = uint64(header.byteOrder.Uint16(countBuf[:]))
	} else {
		var countBuf [8]byte
		if _, err := io.ReadFull(r, countBuf[:]); err != nil {
			return nil, 0, fmt.Errorf("读取 BigTIFF IFD 条目数失败: %w", err)
		}
		count = header.byteOrder.Uint64(countBuf[:])
	}

	entrySize := 12
	if header.tiffType == tiffTypeBigTIFF {
		entrySize = 20
	}

	entries := make([]tiffIFDEntry, 0, count)
	for i := uint64(0); i < count; i++ {
		var entryBuf [20]byte
		if _, err := io.ReadFull(r, entryBuf[:entrySize]); err != nil {
			return nil, 0, fmt.Errorf("读取 IFD 条目 %d/%d 失败: %w", i+1, count, err)
		}

		entry := tiffIFDEntry{
			tag:   header.byteOrder.Uint16(entryBuf[0:2]),
			dtype: header.byteOrder.Uint16(entryBuf[2:4]),
		}

		if header.tiffType == tiffTypeClassic {
			entry.count = uint64(header.byteOrder.Uint32(entryBuf[4:8]))
			entry.value = uint64(header.byteOrder.Uint32(entryBuf[8:12]))
		} else {
			entry.count = header.byteOrder.Uint64(entryBuf[4:12])
			entry.value = header.byteOrder.Uint64(entryBuf[12:20])
		}

		entries = append(entries, entry)
	}

	// 读取下一个 IFD 偏移
	var nextIFD uint64
	if header.tiffType == tiffTypeClassic {
		var nextBuf [4]byte
		if _, err := io.ReadFull(r, nextBuf[:]); err != nil {
			return nil, 0, fmt.Errorf("读取下一个 IFD 偏移失败: %w", err)
		}
		nextIFD = uint64(header.byteOrder.Uint32(nextBuf[:]))
	} else {
		var nextBuf [8]byte
		if _, err := io.ReadFull(r, nextBuf[:]); err != nil {
			return nil, 0, fmt.Errorf("读取下一个 BigTIFF IFD 偏移失败: %w", err)
		}
		nextIFD = header.byteOrder.Uint64(nextBuf[:])
	}

	return entries, nextIFD, nil
}

// readTagValueSimple 从 IFD 条目中读取标签的原始字节值
func readTagValueSimple(r io.ReadSeeker, header *tiffHeader, entry tiffIFDEntry) ([]byte, error) {
	size, ok := tiffFieldTypeSize[entry.dtype]
	if !ok {
		return nil, fmt.Errorf("未知的 TIFF 字段类型: %d", entry.dtype)
	}
	totalSize := size * int(entry.count)

	if header.tiffType == tiffTypeClassic {
		if totalSize <= 4 {
			// 内联数据：从 entry.value 的字节中提取
			// 对于 SHORT 值，左对齐存储在 4 字节中
			buf := make([]byte, 4)
			header.byteOrder.PutUint32(buf, uint32(entry.value))
			return buf[:totalSize], nil
		}
		// 外部数据
		if _, err := r.Seek(int64(entry.value), io.SeekStart); err != nil {
			return nil, fmt.Errorf("跳转到标签值偏移 %d 失败: %w", entry.value, err)
		}
		buf := make([]byte, totalSize)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, fmt.Errorf("读取标签值失败: %w", err)
		}
		return buf, nil
	}

	// BigTIFF
	if totalSize <= 8 {
		buf := make([]byte, 8)
		header.byteOrder.PutUint64(buf, entry.value)
		return buf[:totalSize], nil
	}
	if _, err := r.Seek(int64(entry.value), io.SeekStart); err != nil {
		return nil, fmt.Errorf("跳转到标签值偏移 %d 失败: %w", entry.value, err)
	}
	buf := make([]byte, totalSize)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, fmt.Errorf("读取标签值失败: %w", err)
	}
	return buf, nil
}

// readTagUint16 从标签值中读取 uint16（支持 SHORT 内联数据）
func (h *tiffHeader) readTagUint16(data []byte) uint16 {
	if len(data) >= 2 {
		return h.byteOrder.Uint16(data[:2])
	}
	return 0
}

// readTagUint32 从标签值中读取 uint32（支持 SHORT 内联数据，填充到 4 字节）
func (h *tiffHeader) readTagUint32(data []byte) uint32 {
	if len(data) >= 4 {
		return h.byteOrder.Uint32(data[:4])
	}
	// 对于 SHORT 内联数据（2 字节），填充到 4 字节
	padded := make([]byte, 4)
	copy(padded, data)
	return h.byteOrder.Uint32(padded)
}

// readTagString 从标签值中读取 ASCII 字符串
func (h *tiffHeader) readTagString(data []byte) string {
	end := 0
	for end < len(data) && data[end] != 0 {
		end++
	}
	return string(data[:end])
}

// arwRawMeta 从 ARW 文件中提取的原始元数据
type arwRawMeta struct {
	Width       int
	Height      int
	Orientation int
	DateTime    time.Time
	Make        string
	Model       string
	HasThumbnail bool
	ThumbnailOff uint64
	ThumbnailLen  uint64
	ExifIFDOff   uint64
	GPSIFDOff    uint64
}

// extractARWMetaV2 从 TIFF/ARW 文件中提取原始元数据
func extractARWMetaV2(r io.ReadSeeker) (*arwRawMeta, error) {
	header, err := parseTIFFHeader(r)
	if err != nil {
		return nil, err
	}

	meta := &arwRawMeta{}
	currentOffset := header.ifdOffset

	for currentOffset != 0 {
		entries, nextIFD, err := readIFDEntries(r, header, currentOffset)
		if err != nil {
			return nil, err
		}

		for _, entry := range entries {
			data, err := readTagValueSimple(r, header, entry)
			if err != nil {
				return nil, err
			}

			switch entry.tag {
			case tagImageWidth:
				meta.Width = int(header.readTagUint32(data))
			case tagImageLength:
				meta.Height = int(header.readTagUint32(data))
			case tagOrientation:
				meta.Orientation = int(header.readTagUint16(data))
			case tagDateTime:
				meta.DateTime = parseTIFFDateTime(header.readTagString(data))
			case tagMake:
				meta.Make = header.readTagString(data)
			case tagModel:
				meta.Model = header.readTagString(data)
			case tagJPEGThumbnailOff:
				meta.ThumbnailOff = entry.value
				meta.HasThumbnail = true
			case tagJPEGThumbnailLen:
				meta.ThumbnailLen = entry.value
			case tagExifIFD:
				meta.ExifIFDOff = entry.value
			case tagGPSIFD:
				meta.GPSIFDOff = entry.value
			}
		}

		currentOffset = nextIFD
	}

	return meta, nil
}

// extractJPEGThumbnail 从 ARW 文件中提取内嵌的 JPEG 缩略图
func extractJPEGThumbnail(r io.ReadSeeker, header *tiffHeader, off, length uint64) ([]byte, error) {
	if _, err := r.Seek(int64(off), io.SeekStart); err != nil {
		return nil, fmt.Errorf("跳转到 JPEG 缩略图偏移 %d 失败: %w", off, err)
	}

	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, fmt.Errorf("读取 JPEG 缩略图失败: %w", err)
	}

	// 验证 JPEG 头
	if len(buf) < 4 || buf[0] != 0xFF || buf[1] != 0xD8 {
		return nil, errors.New("提取的数据不是有效的 JPEG 文件")
	}

	return buf, nil
}

// parseTIFFDateTime 解析 TIFF 格式的日期时间字符串 (YYYY:MM:DD HH:MM:SS)
func parseTIFFDateTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse("2006:01:02 15:04:05", s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// arwMetaToImageMeta 将 ARW 原始元数据转换为 image.Meta
func arwMetaToImageMeta(raw *arwRawMeta, mimeType string, fallbackTime time.Time, exifData *EXIFData) *Meta {
	takenAt := fallbackTime
	if !raw.DateTime.IsZero() {
		takenAt = raw.DateTime
	}

	var exif *EXIFData
	if exifData != nil {
		exif = exifData
	} else {
		exif = &EXIFData{
			Make:        raw.Make,
			Model:       raw.Model,
			Orientation: raw.Orientation,
			TakenAt:     takenAt,
		}
	}

	width, height := raw.Width, raw.Height
	if exif.Orientation >= 5 && exif.Orientation <= 8 {
		width, height = raw.Height, raw.Width
	}
	exif.Width = width
	exif.Height = height

	return &Meta{
		Width:    width,
		Height:   height,
		MimeType: mimeType,
		TakenAt:  takenAt,
		EXIF:     exif,
	}
}

// ExtractARWPreview 从 ARW 文件中提取内嵌的 JPEG 预览图并保存到 destPath
func ExtractARWPreview(src io.ReadSeeker, destPath string) error {
	// 解析 TIFF 头
	header, err := parseTIFFHeader(src)
	if err != nil {
		return fmt.Errorf("解析 TIFF 头失败: %w", err)
	}

	// 重置到开头
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("seek 失败: %w", err)
	}

	// 提取元数据以获取 JPEG 缩略图偏移和长度
	raw, err := extractARWMetaV2(src)
	if err != nil {
		return fmt.Errorf("解析 ARW 元数据失败: %w", err)
	}

	if !raw.HasThumbnail || raw.ThumbnailOff == 0 || raw.ThumbnailLen == 0 {
		return fmt.Errorf("ARW 文件中未找到内嵌的 JPEG 预览图")
	}

	// 提取 JPEG 数据
	jpegData, err := extractJPEGThumbnail(src, header, raw.ThumbnailOff, raw.ThumbnailLen)
	if err != nil {
		return fmt.Errorf("提取 JPEG 预览图失败: %w", err)
	}

	// 写入目标文件
	return writeFileFromBytes(destPath, jpegData)
}

// writeFileFromBytes 将字节数据写入文件
func writeFileFromBytes(destPath string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	return os.WriteFile(destPath, data, 0644)
}
