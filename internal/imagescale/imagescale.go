// Package imagescale shrinks photos so they take less space in mail.
//
// JPEG, PNG, and WebP images whose longest side exceeds a limit are scaled
// down. JPEG and WebP come out as JPEG, and PNG stays PNG so screenshots and
// transparency survive. The EXIF orientation of a JPEG is applied before
// encoding, because the encoder writes no EXIF and the photo would otherwise
// arrive sideways. Anything else, including HEIC, is left as it is.
package imagescale

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	DefaultMaxSide = 1600
	MinMaxSide     = 200
	MaxMaxSide     = 8000
	jpegQuality    = 85
	// maxPixels bounds how large an image is decoded, so a small file that
	// claims huge dimensions cannot exhaust memory.
	maxPixels = 100_000_000
)

// Result describes what Shrink did with one file.
type Result struct {
	Name        string
	ContentType string
	Content     []byte
	// Width and Height are the dimensions as displayed, before and after.
	OriginalWidth, OriginalHeight int
	Width, Height                 int
	OriginalBytes                 int
	Scaled                        bool
	// Reason says why an image was left as it is.
	Reason string
}

// Shrink scales an image so its longest side is at most maxSide pixels. A
// file that is not a supported image, is already small enough, or would not
// get smaller comes back unchanged with Scaled false and a Reason.
func Shrink(name, contentType string, content []byte, maxSide int) Result {
	out := Result{Name: name, ContentType: contentType, Content: content, OriginalBytes: len(content)}
	format := sniff(content)
	if format == "" {
		out.Reason = "not a JPEG, PNG, or WebP image"
		return out
	}
	config, err := decodeConfig(format, content)
	if err != nil {
		out.Reason = "could not read the image: " + err.Error()
		return out
	}
	orientation := 1
	if format == "jpeg" {
		orientation = jpegOrientation(content)
	}
	width, height := config.Width, config.Height
	if orientation >= 5 {
		width, height = height, width
	}
	out.OriginalWidth, out.OriginalHeight, out.Width, out.Height = width, height, width, height
	if max(width, height) <= maxSide {
		out.Reason = "already within the size limit"
		return out
	}
	if width*height > maxPixels {
		out.Reason = fmt.Sprintf("%dx%d is too large to decode safely", width, height)
		return out
	}
	source, err := decode(format, content)
	if err != nil {
		out.Reason = "could not decode the image: " + err.Error()
		return out
	}
	newWidth, newHeight := fit(config.Width, config.Height, maxSide)
	scaled := image.NewRGBA(image.Rect(0, 0, newWidth, newHeight))
	op := draw.Src
	if format != "png" {
		// JPEG has no transparency, so a transparent WebP is put on white
		// rather than on black.
		draw.Draw(scaled, scaled.Bounds(), image.White, image.Point{}, draw.Src)
		op = draw.Over
	}
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), source, source.Bounds(), op, nil)
	result := orient(scaled, orientation)

	var encoded bytes.Buffer
	outName, outType := name, "image/jpeg"
	if format == "png" {
		outType = "image/png"
		err = (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&encoded, result)
	} else {
		if format != "jpeg" {
			outName = strings.TrimSuffix(name, filepath.Ext(name)) + ".jpg"
		}
		err = jpeg.Encode(&encoded, result, &jpeg.Options{Quality: jpegQuality})
	}
	if err != nil {
		out.Reason = "could not encode the scaled image: " + err.Error()
		return out
	}
	if encoded.Len() >= len(content) {
		out.Reason = "scaling did not make it smaller"
		return out
	}
	bounds := result.Bounds()
	out.Name, out.ContentType, out.Content = outName, outType, encoded.Bytes()
	out.Width, out.Height, out.Scaled, out.Reason = bounds.Dx(), bounds.Dy(), true, ""
	return out
}

func sniff(content []byte) string {
	switch {
	case bytes.HasPrefix(content, []byte{0xFF, 0xD8, 0xFF}):
		return "jpeg"
	case bytes.HasPrefix(content, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case len(content) >= 12 && string(content[:4]) == "RIFF" && string(content[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

func decodeConfig(format string, content []byte) (image.Config, error) {
	reader := bytes.NewReader(content)
	switch format {
	case "jpeg":
		return jpeg.DecodeConfig(reader)
	case "png":
		return png.DecodeConfig(reader)
	default:
		return webp.DecodeConfig(reader)
	}
}

func decode(format string, content []byte) (image.Image, error) {
	reader := bytes.NewReader(content)
	switch format {
	case "jpeg":
		return jpeg.Decode(reader)
	case "png":
		return png.Decode(reader)
	default:
		return webp.Decode(reader)
	}
}

// fit returns the dimensions that keep the aspect ratio with the longest
// side at maxSide.
func fit(width, height, maxSide int) (int, int) {
	if width >= height {
		return maxSide, max(1, (height*maxSide+width/2)/width)
	}
	return max(1, (width*maxSide+height/2)/height), maxSide
}

// orient turns an image as its EXIF orientation (1 to 8) says it should be
// displayed.
func orient(src *image.RGBA, orientation int) *image.RGBA {
	if orientation < 2 || orientation > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			var sx, sy int
			switch orientation {
			case 2: // mirrored
				sx, sy = w-1-x, y
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4: // mirrored upside down
				sx, sy = x, h-1-y
			case 5: // transposed
				sx, sy = y, x
			case 6: // turned 90° clockwise to display
				sx, sy = y, h-1-x
			case 7: // transversed
				sx, sy = w-1-y, h-1-x
			case 8: // turned 90° counterclockwise to display
				sx, sy = w-1-y, x
			}
			si, di := src.PixOffset(sx, sy), dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

// jpegOrientation reads the EXIF orientation tag of a JPEG, or returns 1.
func jpegOrientation(content []byte) int {
	for i := 2; i+4 <= len(content); {
		if content[i] != 0xFF {
			return 1
		}
		marker := content[i+1]
		if marker == 0xD8 || (marker >= 0xD0 && marker <= 0xD7) || marker == 0x01 || marker == 0xFF {
			i += 2
			if marker == 0xFF {
				i--
			}
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // image data starts; no EXIF before it
			return 1
		}
		length := int(content[i+2])<<8 | int(content[i+3])
		if length < 2 || i+2+length > len(content) {
			return 1
		}
		segment := content[i+4 : i+2+length]
		if marker == 0xE1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			return exifOrientation(segment[6:])
		}
		i += 2 + length
	}
	return 1
}

func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var u16 func([]byte) int
	var u32 func([]byte) int
	switch string(tiff[:2]) {
	case "II":
		u16 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 }
		u32 = func(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 | int(b[3])<<24 }
	case "MM":
		u16 = func(b []byte) int { return int(b[0])<<8 | int(b[1]) }
		u32 = func(b []byte) int { return int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3]) }
	default:
		return 1
	}
	ifd := u32(tiff[4:8])
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	count := u16(tiff[ifd:])
	for n := range count {
		entry := ifd + 2 + n*12
		if entry+12 > len(tiff) {
			return 1
		}
		if u16(tiff[entry:]) == 0x0112 && u16(tiff[entry+2:]) == 3 { // Orientation, SHORT
			if value := u16(tiff[entry+8:]); value >= 1 && value <= 8 {
				return value
			}
			return 1
		}
	}
	return 1
}
