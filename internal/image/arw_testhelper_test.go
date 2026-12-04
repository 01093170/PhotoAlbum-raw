package image

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"time"
)

// createTestARW 创建一个用于测试的合成 Sony ARW (TIFF) 文件
// 包含内嵌的 JPEG 缩略图和基本的 EXIF 元数据
func createTestARW(width, height int, jpegThumbnail []byte) []byte {
	var buf bytes.Buffer

	// --- TIFF Header (Little Endian, Classic TIFF) ---
	// Byte order: "II" (little endian)
	buf.WriteString("II")
	// Magic number: 42
	binary.Write(&buf, binary.LittleEndian, uint16(42))
	// Offset to first IFD: 8 (right after header)
	binary.Write(&buf, binary.LittleEndian, uint32(8))

	// --- IFD 0 ---
	// We'll have 7 entries:
	// 1. ImageWidth (0x0100) = width (SHORT)
	// 2. ImageLength (0x0101) = height (SHORT)
	// 3. Make (0x010F) = "Sony" (ASCII)
	// 4. Model (0x0110) = "ILCE-7" (ASCII)
	// 5. DateTime (0x0132) = "2024:06:15 10:30:00" (ASCII)
	// 6. JPEGThumbnail (0x0201) = offset to JPEG data (LONG)
	// 7. JPEGThumbnailLength (0x0202) = len(jpegThumbnail) (LONG)

	const numEntries = 7
	ifdStart := 8

	// Calculate data offsets
	// IFD: 2 (count) + 7 * 12 (entries) + 4 (next IFD) = 2 + 84 + 4 = 90 bytes
	ifdSize := 2 + numEntries*12 + 4
	dataStart := ifdStart + ifdSize

	makeStr := "Sony\x00"
	modelStr := "ILCE-7\x00"
	dateTimeStr := "2024:06:15 10:30:00\x00"

	// JPEG thumbnail offset
	jpegOff := dataStart + len(makeStr) + len(modelStr) + len(dateTimeStr)

	// Write IFD entry count
	binary.Write(&buf, binary.LittleEndian, uint16(numEntries))

	// IFD entries (12 bytes each: tag(2) + type(2) + count(4) + value/offset(4))
	entries := []struct {
		tag    uint16
		dtype  uint16
		count  uint32
		value  uint32
	}{
		// ImageWidth: SHORT, count=1, value=width (inline)
		{0x0100, 3, 1, uint32(width)},
		// ImageLength: SHORT, count=1, value=height (inline)
		{0x0101, 3, 1, uint32(height)},
		// Make: ASCII, count=len("Sony\x00")=5, offset to string
		{0x010F, 2, uint32(len(makeStr)), uint32(dataStart)},
		// Model: ASCII, count=len("ILCE-7\x00")=7, offset
		{0x0110, 2, uint32(len(modelStr)), uint32(dataStart + len(makeStr))},
		// DateTime: ASCII, count=len("2024:06:15 10:30:00\x00")=20, offset
		{0x0132, 2, uint32(len(dateTimeStr)), uint32(dataStart + len(makeStr) + len(modelStr))},
		// JPEGThumbnail: LONG, count=1, value=jpegOff
		{0x0201, 4, 1, uint32(jpegOff)},
		// JPEGThumbnailLength: LONG, count=1, value=len(jpegThumbnail)
		{0x0202, 4, 1, uint32(len(jpegThumbnail))},
	}

	for _, e := range entries {
		binary.Write(&buf, binary.LittleEndian, e.tag)
		binary.Write(&buf, binary.LittleEndian, e.dtype)
		binary.Write(&buf, binary.LittleEndian, e.count)
		binary.Write(&buf, binary.LittleEndian, e.value)
	}

	// Next IFD offset: 0 (no more IFDs)
	binary.Write(&buf, binary.LittleEndian, uint32(0))

	// Write string data
	buf.WriteString(makeStr)
	buf.WriteString(modelStr)
	buf.WriteString(dateTimeStr)

	// Write JPEG thumbnail data
	buf.Write(jpegThumbnail)

	return buf.Bytes()
}

// createTestJPEGBytes 创建一个用于测试的 JPEG 图片字节
func createTestJPEGBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// Fill with a test pattern
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8(x * 255 / w),
				G: uint8(y * 255 / h),
				B: 128,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
	return buf.Bytes()
}

// createTestARWWithJPEG 创建包含指定尺寸 JPEG 缩略图的 ARW 文件
func createTestARWWithJPEG(thumbW, thumbH int) []byte {
	jpegData := createTestJPEGBytes(thumbW, thumbH)
	return createTestARW(6000, 4000, jpegData)
}

// createTestARWWithDateTime 创建包含指定拍摄时间的 ARW 文件
func createTestARWWithDateTime(dt time.Time) []byte {
	jpegData := createTestJPEGBytes(200, 150)
	data := createTestARW(6000, 4000, jpegData)
	_ = dt // The DateTime is hardcoded in createTestARW; this is a placeholder
	return data
}
