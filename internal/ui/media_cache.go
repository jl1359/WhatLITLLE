//go:build windows || cgo

// Cache acotada en memoria de miniaturas decodificadas (fotos, stickers y codigo QR).
// Limita el numero de imagenes en RAM para evitar que el consumo crezca al navegar muchos chats.
package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"sync"
	"time"

	"gioui.org/op/paint"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

type cachedImg struct {
	op   paint.ImageOp
	size image.Point
}

type imgCache struct {
	mu      sync.Mutex
	max     int
	order   []string
	entries map[string]cachedImg
	loading map[string]bool
	failed  map[string]time.Time
}

func newImgCache(maxItems int) *imgCache {
	if maxItems <= 0 {
		maxItems = 24
	}
	return &imgCache{
		max:     maxItems,
		entries: make(map[string]cachedImg, maxItems),
		loading: make(map[string]bool),
		failed:  make(map[string]time.Time),
	}
}

func (c *imgCache) Get(key string) (cachedImg, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *imgCache) isFailedLocked(key string) bool {
	ts, ok := c.failed[key]
	if !ok {
		return false
	}
	if time.Since(ts) > 2*time.Minute {
		delete(c.failed, key)
		return false
	}
	return true
}

func (c *imgCache) IsLoadingOrFailed(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loading[key] || c.isFailedLocked(key)
}

func (c *imgCache) MarkLoading(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loading[key] || c.isFailedLocked(key) {
		return false
	}
	if _, ok := c.entries[key]; ok {
		return false
	}
	c.loading[key] = true
	return true
}

func (c *imgCache) Put(key string, img image.Image, maxDim int) {
	resized := resizeKeepAspect(img, maxDim)
	op := paint.NewImageOp(resized)

	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.loading, key)
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
	}
	c.entries[key] = cachedImg{op: op, size: resized.Bounds().Size()}

	// Expulsa las miniaturas mas antiguas para mantener la RAM siempre baja
	for len(c.order) > c.max {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
}

func (c *imgCache) MarkFailed(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.loading, key)
	c.failed[key] = time.Now()
}

func (c *imgCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order = nil
	c.entries = make(map[string]cachedImg, c.max)
	c.loading = make(map[string]bool)
	c.failed = make(map[string]time.Time)
}

func decodeImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	return img, err
}

func decodeDataURLImage(dataURL string) (image.Image, error) {
	idx := strings.Index(dataURL, ",")
	if idx >= 0 {
		dataURL = dataURL[idx+1:]
	}
	raw, err := base64.StdEncoding.DecodeString(dataURL)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

func resizeKeepAspect(src image.Image, maxDim int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	nw, nh := w, h
	if maxDim > 0 && (w > maxDim || h > maxDim) {
		if w >= h {
			nw = maxDim
			nh = (h * maxDim) / w
		} else {
			nh = maxDim
			nw = (w * maxDim) / h
		}
		if nw < 1 {
			nw = 1
		}
		if nh < 1 {
			nh = 1
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	return dst
}
