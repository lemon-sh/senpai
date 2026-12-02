//go:build windows

package senpai

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/bits"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	cfDIB         uint32 = 8
	cfUnicodeText uint32 = 13
	cfHDrop       uint32 = 15
	cfDIBV5       uint32 = 17

	biRGB       uint32 = 0
	biBitfields uint32 = 3
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")

	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procRegisterClipboardFormatW   = user32.NewProc("RegisterClipboardFormatW")
	procCountClipboardFormats      = user32.NewProc("CountClipboardFormats")

	procGlobalLock    = kernel32.NewProc("GlobalLock")
	procGlobalUnlock  = kernel32.NewProc("GlobalUnlock")
	procGlobalSize    = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory = kernel32.NewProc("RtlMoveMemory")

	procDragQueryFileW = shell32.NewProc("DragQueryFileW")

	cfPNG, _      = registerClipboardFormat("PNG")
	cfImagePNG, _ = registerClipboardFormat("image/png")
)

func registerClipboardFormat(name string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	r, _, err := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(p)))
	if r == 0 {
		return 0, err
	}
	return uint32(r), nil
}

func isClipboardFormatAvailable(format uint32) bool {
	if format == 0 {
		return false
	}
	r, _, _ := procIsClipboardFormatAvailable.Call(uintptr(format))
	return r != 0
}

func openClipboard() error {
	var err error
	for i := 0; i < 5; i++ {
		var r uintptr
		r, _, err = procOpenClipboard.Call(0)
		if r != 0 {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("opening clipboard: %v", err)
}

func readClipboardBytes(format uint32) ([]byte, error) {
	hMem, _, err := procGetClipboardData.Call(uintptr(format))
	if hMem == 0 {
		return nil, fmt.Errorf("reading clipboard data: %v", err)
	}
	size, _, err := procGlobalSize.Call(hMem)
	if size == 0 {
		return nil, fmt.Errorf("clipboard data is empty: %v", err)
	}
	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return nil, fmt.Errorf("locking clipboard memory: %v", err)
	}
	defer procGlobalUnlock.Call(hMem)

	buf := make([]byte, size)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, size)
	return buf, nil
}

func readClipboardDropFile() (string, error) {
	hDrop, _, err := procGetClipboardData.Call(uintptr(cfHDrop))
	if hDrop == 0 {
		return "", fmt.Errorf("reading clipboard file list: %v", err)
	}
	n, _, _ := procDragQueryFileW.Call(hDrop, 0, 0, 0)
	if n == 0 {
		return "", fmt.Errorf("clipboard file list is empty")
	}
	buf := make([]uint16, n+1)
	r, _, _ := procDragQueryFileW.Call(hDrop, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return "", fmt.Errorf("reading clipboard file path")
	}
	return windows.UTF16ToString(buf), nil
}

func readClipboard() (io.ReadCloser, string, error) {
	if err := openClipboard(); err != nil {
		return nil, "", err
	}
	defer procCloseClipboard.Call()

	for _, format := range []uint32{cfPNG, cfImagePNG} {
		if isClipboardFormatAvailable(format) {
			data, err := readClipboardBytes(format)
			if err != nil {
				return nil, "", fmt.Errorf("reading clipboard: %v", err)
			}
			return io.NopCloser(bytes.NewReader(data)), "image/png", nil
		}
	}

	if isClipboardFormatAvailable(cfHDrop) {
		path, err := readClipboardDropFile()
		if err != nil {
			return nil, "", err
		}
		fi, err := os.Stat(path)
		if err != nil {
			return nil, "", fmt.Errorf("opening clipboard file: %v", err)
		}
		if fi.IsDir() {
			return nil, "", fmt.Errorf("cannot upload directory from clipboard")
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, "", fmt.Errorf("opening clipboard file: %v", err)
		}
		mimetype := mime.TypeByExtension(filepath.Ext(path))
		if mimetype == "" {
			mimetype = "application/octet-stream"
		}
		return f, mimetype, nil
	}

	for _, format := range []uint32{cfDIBV5, cfDIB} {
		if isClipboardFormatAvailable(format) {
			data, err := readClipboardBytes(format)
			if err != nil {
				return nil, "", fmt.Errorf("reading clipboard: %v", err)
			}
			img, err := decodeDIB(data)
			if err != nil {
				return nil, "", fmt.Errorf("decoding clipboard image: %v", err)
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return nil, "", fmt.Errorf("encoding clipboard image: %v", err)
			}
			return io.NopCloser(&buf), "image/png", nil
		}
	}

	if isClipboardFormatAvailable(cfUnicodeText) {
		data, err := readClipboardBytes(cfUnicodeText)
		if err != nil {
			return nil, "", fmt.Errorf("reading clipboard: %v", err)
		}
		text := decodeUTF16LE(data)
		if text == "" {
			return nil, "", fmt.Errorf("clipboard is empty")
		}
		return io.NopCloser(strings.NewReader(text)), "text/plain;charset=utf-8", nil
	}

	count, _, _ := procCountClipboardFormats.Call()
	if count == 0 {
		return nil, "", fmt.Errorf("clipboard is empty")
	}
	return nil, "", fmt.Errorf("clipboard does not contain a supported format")
}

func decodeUTF16LE(data []byte) string {
	u16 := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		v := binary.LittleEndian.Uint16(data[i:])
		if v == 0 {
			break
		}
		u16 = append(u16, v)
	}
	return windows.UTF16ToString(u16)
}

func decodeDIB(data []byte) (image.Image, error) {
	if len(data) < 40 {
		return nil, fmt.Errorf("DIB header too short")
	}
	headerSize := int(binary.LittleEndian.Uint32(data[0:4]))
	if headerSize < 40 || headerSize > len(data) {
		return nil, fmt.Errorf("invalid DIB header size: %d", headerSize)
	}
	width := int(int32(binary.LittleEndian.Uint32(data[4:8])))
	rawHeight := int(int32(binary.LittleEndian.Uint32(data[8:12])))
	topDown := rawHeight < 0
	height := rawHeight
	if topDown {
		height = -height
	}
	if width <= 0 || height <= 0 || int64(width)*int64(height) > 100_000_000 {
		return nil, fmt.Errorf("invalid DIB dimensions: %dx%d", width, rawHeight)
	}
	planes := binary.LittleEndian.Uint16(data[12:14])
	bpp := int(binary.LittleEndian.Uint16(data[14:16]))
	compression := binary.LittleEndian.Uint32(data[16:20])
	clrUsed := int(binary.LittleEndian.Uint32(data[32:36]))
	if planes != 1 {
		return nil, fmt.Errorf("unsupported DIB planes: %d", planes)
	}
	if compression != biRGB && compression != biBitfields {
		return nil, fmt.Errorf("unsupported DIB compression: %d", compression)
	}

	offset := headerSize
	var rMask, gMask, bMask, aMask uint32
	if compression == biBitfields {
		if headerSize == 40 {
			if len(data) < offset+12 {
				return nil, fmt.Errorf("DIB bitfields truncated")
			}
			rMask = binary.LittleEndian.Uint32(data[offset : offset+4])
			gMask = binary.LittleEndian.Uint32(data[offset+4 : offset+8])
			bMask = binary.LittleEndian.Uint32(data[offset+8 : offset+12])
			offset += 12
		} else if headerSize >= 52 {
			rMask = binary.LittleEndian.Uint32(data[40:44])
			gMask = binary.LittleEndian.Uint32(data[44:48])
			bMask = binary.LittleEndian.Uint32(data[48:52])
			if headerSize >= 56 {
				aMask = binary.LittleEndian.Uint32(data[52:56])
			}
		} else {
			return nil, fmt.Errorf("unsupported DIB bitfields header size: %d", headerSize)
		}
	} else if bpp == 16 {
		rMask, gMask, bMask = 0x7c00, 0x03e0, 0x001f
	} else if bpp == 32 {
		rMask, gMask, bMask = 0x00ff0000, 0x0000ff00, 0x000000ff
		if headerSize >= 56 {
			aMask = binary.LittleEndian.Uint32(data[52:56])
		}
	}

	var palette []color.RGBA
	if bpp <= 8 {
		if bpp != 8 {
			return nil, fmt.Errorf("unsupported DIB bpp: %d", bpp)
		}
		if clrUsed == 0 {
			clrUsed = 256
		}
		if clrUsed < 0 || clrUsed > 256 || len(data) < offset+clrUsed*4 {
			return nil, fmt.Errorf("invalid DIB color table")
		}
		palette = make([]color.RGBA, clrUsed)
		for i := range palette {
			palette[i] = color.RGBA{
				R: data[offset+i*4+2],
				G: data[offset+i*4+1],
				B: data[offset+i*4+0],
				A: 0xff,
			}
		}
		offset += clrUsed * 4
	}

	if headerSize >= 124 {
		profileData := int(binary.LittleEndian.Uint32(data[112:116]))
		profileSize := int(binary.LittleEndian.Uint32(data[116:120]))
		if profileData == offset && profileSize > 0 {
			offset += profileSize
		}
	}

	stride := ((width*bpp + 31) / 32) * 4
	if offset < 0 || int64(offset)+int64(stride)*int64(height) > int64(len(data)) {
		return nil, fmt.Errorf("DIB pixel data truncated")
	}
	pixels := data[offset:]

	rowY := func(row int) int {
		if topDown {
			return row
		}
		return height - 1 - row
	}

	if bpp == 8 {
		cp := make(color.Palette, len(palette))
		for i, c := range palette {
			cp[i] = c
		}
		img := image.NewPaletted(image.Rect(0, 0, width, height), cp)
		for row := 0; row < height; row++ {
			src := pixels[row*stride : row*stride+width]
			dstY := rowY(row)
			copy(img.Pix[dstY*img.Stride:dstY*img.Stride+width], src)
		}
		return img, nil
	}

	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	switch bpp {
	case 24:
		for row := 0; row < height; row++ {
			src := pixels[row*stride:]
			dst := img.Pix[rowY(row)*img.Stride:]
			for x := 0; x < width; x++ {
				dst[x*4+0] = src[x*3+2]
				dst[x*4+1] = src[x*3+1]
				dst[x*4+2] = src[x*3+0]
				dst[x*4+3] = 0xff
			}
		}
	case 16, 32:
		rShift, rWidth := maskParams(rMask)
		gShift, gWidth := maskParams(gMask)
		bShift, bWidth := maskParams(bMask)
		aShift, aWidth := maskParams(aMask)
		for row := 0; row < height; row++ {
			src := pixels[row*stride:]
			dst := img.Pix[rowY(row)*img.Stride:]
			for x := 0; x < width; x++ {
				var v uint32
				if bpp == 16 {
					v = uint32(binary.LittleEndian.Uint16(src[x*2:]))
				} else {
					v = binary.LittleEndian.Uint32(src[x*4:])
				}
				a := uint8(0xff)
				if aMask != 0 {
					a = extractChannel(v, aMask, aShift, aWidth)
				}
				dst[x*4+0] = extractChannel(v, rMask, rShift, rWidth)
				dst[x*4+1] = extractChannel(v, gMask, gShift, gWidth)
				dst[x*4+2] = extractChannel(v, bMask, bShift, bWidth)
				dst[x*4+3] = a
			}
		}
	default:
		return nil, fmt.Errorf("unsupported DIB bpp: %d", bpp)
	}
	return img, nil
}

func maskParams(mask uint32) (shift, width int) {
	if mask == 0 {
		return 0, 0
	}
	return bits.TrailingZeros32(mask), bits.OnesCount32(mask)
}

func extractChannel(v, mask uint32, shift, width int) uint8 {
	if mask == 0 || width == 0 {
		return 0
	}
	c := (v & mask) >> shift
	if width == 8 {
		return uint8(c)
	}
	return uint8((uint64(c) * 255) / ((uint64(1) << width) - 1))
}
