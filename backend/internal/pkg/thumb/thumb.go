// Package thumb 提供图片缩略图生成：在纯 Go 环境下解码常见图片格式，
// 等比缩放后以 JPEG 编码，并保证输出体积不超过给定上限（默认 50KB）。
package thumb

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"

	_ "image/gif"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// 默认缩略图参数。
const (
	DefaultMaxDimension = 320
	MaxBytes            = 50 * 1024

	// 输入保护：单张图片压缩数据最多读取 64MB，解码像素总数不超过 4000 万（防解压炸弹）。
	maxInputBytes = 64 << 20
	maxPixels     = 40_000_000
)

// 错误定义。
var (
	// ErrUnsupported 图片格式不支持或文件损坏。
	ErrUnsupported = errors.New("thumb: 不支持的图片格式")
	// ErrInputTooLarge 输入文件过大。
	ErrInputTooLarge = errors.New("thumb: 图片文件过大")
	// ErrDimensionsTooLarge 图片分辨率过高。
	ErrDimensionsTooLarge = errors.New("thumb: 图片分辨率过高")
	// ErrTooLarge 压缩后仍无法满足体积上限。
	ErrTooLarge = errors.New("thumb: 无法压缩到目标体积内")
)

// GenerateFile 从本地文件生成缩略图。
func GenerateFile(path string, maxDim, maxBytes int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Generate(f, maxDim, maxBytes)
}

// Generate 读取图片并生成不超过 maxBytes 字节的 JPEG 缩略图。
// 先按 maxDim 等比缩放（不放大），再逐步降低 JPEG 质量；仍超限时继续缩小尺寸重试。
func Generate(r io.Reader, maxDim, maxBytes int) ([]byte, error) {
	if maxDim <= 0 {
		maxDim = DefaultMaxDimension
	}
	if maxBytes <= 0 {
		maxBytes = MaxBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, maxInputBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: 空文件", ErrUnsupported)
	}
	if len(data) > maxInputBytes {
		return nil, ErrInputTooLarge
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("%w: 无效尺寸", ErrUnsupported)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, ErrDimensionsTooLarge
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	img := flatten(resizeToFit(src, maxDim))
	qualities := []int{82, 72, 62, 52, 42, 32}
	for attempt := 0; attempt < 6; attempt++ {
		for _, q := range qualities {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
				return nil, err
			}
			if buf.Len() <= maxBytes {
				return buf.Bytes(), nil
			}
		}
		b := img.Bounds()
		nw, nh := b.Dx()*4/5, b.Dy()*4/5
		if nw < 16 || nh < 16 {
			break
		}
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	return nil, ErrTooLarge
}

// resizeToFit 等比缩放到不超过 maxDim 的最大边；原图不超过该尺寸时原样返回（不放大）。
func resizeToFit(src image.Image, maxDim int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || (w <= maxDim && h <= maxDim) {
		return src
	}
	dw, dh := w, h
	if w >= h {
		dw = maxDim
		dh = h * maxDim / w
	} else {
		dh = maxDim
		dw = w * maxDim / h
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

// flatten 将带透明通道的图片合成到白色背景上（JPEG 不支持透明通道）。
func flatten(img image.Image) image.Image {
	if opaque, ok := img.(interface{ Opaque() bool }); ok && opaque.Opaque() {
		return img
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}
