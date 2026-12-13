//go:build windows || cgo

package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestImgCacheLRUBoundAndResize(t *testing.T) {
	cache := newImgCache(2)

	// Large 400x200 image should resize proportionally to 100x50
	src := image.NewRGBA(image.Rect(0, 0, 400, 200))
	cache.Put("k1", src, 100)
	v1, ok := cache.Get("k1")
	if !ok {
		t.Fatalf("expected k1 in cache")
	}
	if v1.size.X != 100 || v1.size.Y != 50 {
		t.Fatalf("expected resized 100x50, got %dx%d", v1.size.X, v1.size.Y)
	}

	cache.Put("k2", src, 100)
	cache.Put("k3", src, 100)

	// k1 should have been evicted because max=2
	if _, ok := cache.Get("k1"); ok {
		t.Fatalf("expected k1 to be evicted from LRU cache")
	}
	if _, ok := cache.Get("k2"); !ok {
		t.Fatalf("expected k2 to remain in cache")
	}
	if _, ok := cache.Get("k3"); !ok {
		t.Fatalf("expected k3 to remain in cache")
	}
}

func TestDecodeDataURLImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 0, G: 168, B: 132, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode failed: %v", err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	decoded, err := decodeDataURLImage(dataURL)
	if err != nil {
		t.Fatalf("decodeDataURLImage failed: %v", err)
	}
	if decoded.Bounds().Dx() != 16 || decoded.Bounds().Dy() != 16 {
		t.Fatalf("unexpected decoded bounds: %v", decoded.Bounds())
	}
}
