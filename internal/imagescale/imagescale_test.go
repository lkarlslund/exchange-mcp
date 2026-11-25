package imagescale

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// twoColors returns a width x height image whose left half is red and right
// half blue.
func twoColors(width, height int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			c := color.NRGBA{R: 255, A: 255}
			if x >= width/2 {
				c = color.NRGBA{B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func encodeJPEG(t *testing.T, img image.Image, orientation int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	if orientation == 0 {
		return buf.Bytes()
	}
	// A big-endian TIFF with one IFD entry: Orientation, SHORT, count 1.
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(orientation), 0, 0, 0, 0, 0, 0}
	segment := append([]byte("Exif\x00\x00"), tiff...)
	app1 := append([]byte{0xFF, 0xE1, byte((len(segment) + 2) >> 8), byte(len(segment) + 2)}, segment...)
	data := buf.Bytes()
	return append(append(append([]byte{}, data[:2]...), app1...), data[2:]...)
}

func isRed(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r > 0xC000 && g < 0x4000 && b < 0x4000
}

func isBlue(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return b > 0xC000 && r < 0x4000 && g < 0x4000
}

func TestShrinkScalesJPEG(t *testing.T) {
	original := encodeJPEG(t, twoColors(2000, 1000), 0)
	got := Shrink("photo.jpeg", "image/jpeg", original, 400)
	if !got.Scaled || got.Width != 400 || got.Height != 200 || got.OriginalWidth != 2000 || got.OriginalHeight != 1000 {
		t.Fatalf("scaled %v to %dx%d from %dx%d: %s", got.Scaled, got.Width, got.Height, got.OriginalWidth, got.OriginalHeight, got.Reason)
	}
	if got.Name != "photo.jpeg" || got.ContentType != "image/jpeg" || len(got.Content) >= len(original) {
		t.Fatalf("name %q type %q size %d of %d", got.Name, got.ContentType, len(got.Content), len(original))
	}
	img, err := jpeg.Decode(bytes.NewReader(got.Content))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 400 || img.Bounds().Dy() != 200 || !isRed(img.At(50, 100)) || !isBlue(img.At(350, 100)) {
		t.Fatalf("decoded %v with colours %v and %v", img.Bounds(), img.At(50, 100), img.At(350, 100))
	}
}

func TestShrinkAppliesEXIFOrientation(t *testing.T) {
	// Orientation 6: the stored image must be turned 90° clockwise, which
	// puts its left (red) half on top.
	got := Shrink("phone.jpg", "image/jpeg", encodeJPEG(t, twoColors(2000, 1000), 6), 400)
	if !got.Scaled || got.Width != 200 || got.Height != 400 || got.OriginalWidth != 1000 || got.OriginalHeight != 2000 {
		t.Fatalf("scaled %v to %dx%d from %dx%d: %s", got.Scaled, got.Width, got.Height, got.OriginalWidth, got.OriginalHeight, got.Reason)
	}
	img, err := jpeg.Decode(bytes.NewReader(got.Content))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != 200 || !isRed(img.At(100, 50)) || !isBlue(img.At(100, 350)) {
		t.Fatalf("decoded %v with top %v and bottom %v", img.Bounds(), img.At(100, 50), img.At(100, 350))
	}
}

func TestOrientMapsEveryCorner(t *testing.T) {
	// A 3x2 image with distinct pixels; each orientation must place the
	// stored top-left pixel where EXIF says.
	src := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for i := range src.Pix {
		src.Pix[i] = byte(i)
	}
	topLeft := src.RGBAAt(0, 0)
	want := map[int]image.Point{1: {0, 0}, 2: {2, 0}, 3: {2, 1}, 4: {0, 1}, 5: {0, 0}, 6: {1, 0}, 7: {1, 2}, 8: {0, 2}}
	for orientation, at := range want {
		dst := orient(src, orientation)
		if orientation >= 5 && (dst.Bounds().Dx() != 2 || dst.Bounds().Dy() != 3) {
			t.Fatalf("orientation %d: bounds %v", orientation, dst.Bounds())
		}
		if dst.RGBAAt(at.X, at.Y) != topLeft {
			t.Fatalf("orientation %d: stored top-left pixel is not at %v", orientation, at)
		}
	}
}

func TestShrinkKeepsTransparentPNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1200, 600))
	for y := range 600 {
		for x := range 1200 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 31), G: uint8(y * 17), B: uint8(x*y + 7), A: uint8(x / 5)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	got := Shrink("diagram.png", "image/png", buf.Bytes(), 300)
	if !got.Scaled || got.ContentType != "image/png" || got.Name != "diagram.png" || got.Width != 300 || got.Height != 150 {
		t.Fatalf("scaled %v to %q %s %dx%d: %s", got.Scaled, got.Name, got.ContentType, got.Width, got.Height, got.Reason)
	}
	decoded, err := png.Decode(bytes.NewReader(got.Content))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := decoded.At(2, 75).RGBA(); a > 0x2000 {
		t.Fatalf("left edge alpha = %#x, want nearly transparent", a)
	}
}

func TestShrinkLeavesOtherFilesAlone(t *testing.T) {
	small := encodeJPEG(t, twoColors(300, 200), 0)
	cases := map[string]struct {
		content []byte
		reason  string
	}{
		"text":  {[]byte("just text"), "not a JPEG, PNG, or WebP image"},
		"small": {small, "already within the size limit"},
		"heic":  {append([]byte{0, 0, 0, 24}, []byte("ftypheic")...), "not a JPEG, PNG, or WebP image"},
	}
	for name, c := range cases {
		got := Shrink(name, "application/octet-stream", c.content, 1600)
		if got.Scaled || got.Reason != c.reason || !bytes.Equal(got.Content, c.content) || got.Name != name {
			t.Fatalf("%s: scaled %v, name %q: %s", name, got.Scaled, got.Name, got.Reason)
		}
	}
}

func TestShrinkRefusesHugeDimensions(t *testing.T) {
	// A PNG header claiming 20000x20000 pixels; the image data is never read.
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1)))
	data := buf.Bytes()
	data[16], data[17], data[18], data[19] = 0, 0, 0x4E, 0x20
	data[20], data[21], data[22], data[23] = 0, 0, 0x4E, 0x20
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	got := Shrink("bomb.png", "image/png", data, 1600)
	if got.Scaled || got.Reason != "20000x20000 is too large to decode safely" {
		t.Fatalf("scaled %v to %dx%d from %dx%d: %s", got.Scaled, got.Width, got.Height, got.OriginalWidth, got.OriginalHeight, got.Reason)
	}
}
