package ews

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"testing"
)

func TestValidateContactPhoto(t *testing.T) {
	jpegPhoto := encodeTestPhoto(t, func(w io.Writer, image image.Image) error {
		return jpeg.Encode(w, image, nil)
	})
	pngPhoto := encodeTestPhoto(t, png.Encode)
	tests := []struct {
		name        string
		content     []byte
		wantType    string
		wantName    string
		wantErrText string
	}{
		{name: "jpeg", content: jpegPhoto, wantType: "image/jpeg", wantName: "ContactPicture.jpg"},
		{name: "png", content: pngPhoto, wantType: "image/png", wantName: "ContactPicture.png"},
		{name: "not an image", content: []byte("not a photo"), wantErrText: "not a valid JPEG, PNG, or GIF"},
		{name: "truncated image data", content: jpegPhoto[:len(jpegPhoto)-20], wantErrText: "corrupt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			contentType, name, err := validateContactPhoto(tt.content)
			if tt.wantErrText != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrText) {
					t.Fatalf("validateContactPhoto() error = %v, want containing %q", err, tt.wantErrText)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if contentType != tt.wantType || name != tt.wantName {
				t.Fatalf("validateContactPhoto() = %q, %q; want %q, %q", contentType, name, tt.wantType, tt.wantName)
			}
		})
	}
}

func encodeTestPhoto(t *testing.T, encode func(io.Writer, image.Image) error) []byte {
	t.Helper()
	photo := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	photo.Set(0, 0, color.NRGBA{R: 0xff, A: 0xff})
	photo.Set(1, 0, color.NRGBA{G: 0xff, A: 0xff})
	photo.Set(0, 1, color.NRGBA{B: 0xff, A: 0xff})
	photo.Set(1, 1, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff})
	var output bytes.Buffer
	if err := encode(&output, photo); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
