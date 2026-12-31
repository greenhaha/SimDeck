package core

import (
	"bytes"
	"image"
	"image/jpeg"
)

func encodePreview(p []byte, w, h int) ([]byte, error) {
	img := &image.RGBA{Pix: p, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 82})
	return buf.Bytes(), err
}
