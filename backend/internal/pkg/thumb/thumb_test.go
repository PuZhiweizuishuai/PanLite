package thumb

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 255 / w), G: uint8(y * 255 / h), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编码测试图片失败: %v", err)
	}
	return buf.Bytes()
}

func TestGenerateWithinSizeLimit(t *testing.T) {
	src := makeTestPNG(t, 1600, 1200)
	out, err := Generate(bytes.NewReader(src), 320, MaxBytes)
	if err != nil {
		t.Fatalf("生成缩略图失败: %v", err)
	}
	if len(out) == 0 || len(out) > MaxBytes {
		t.Fatalf("缩略图体积异常: %d bytes (上限 %d)", len(out), MaxBytes)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("缩略图不是有效 JPEG: %v", err)
	}
	if cfg.Width != 320 || cfg.Height != 240 {
		t.Fatalf("缩略图尺寸 = %dx%d，期望 320x240", cfg.Width, cfg.Height)
	}
}

func TestGenerateTinyImageNotUpscaled(t *testing.T) {
	src := makeTestPNG(t, 40, 30)
	out, err := Generate(bytes.NewReader(src), 320, MaxBytes)
	if err != nil {
		t.Fatalf("生成缩略图失败: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("解析缩略图失败: %v", err)
	}
	if cfg.Width != 40 || cfg.Height != 30 {
		t.Fatalf("小图不应放大: got %dx%d", cfg.Width, cfg.Height)
	}
}

func TestGenerateRejectsInvalid(t *testing.T) {
	if _, err := Generate(bytes.NewReader([]byte("not an image")), 320, MaxBytes); err == nil {
		t.Fatalf("非图片输入应返回错误")
	}
}

func TestGenerateTightByteBudget(t *testing.T) {
	// 极小体积预算：应当通过降低质量 / 继续缩小尺寸来满足上限，或明确报错
	src := makeTestPNG(t, 800, 600)
	out, err := Generate(bytes.NewReader(src), 320, 2*1024)
	if err != nil {
		if err != ErrTooLarge {
			t.Fatalf("异常错误: %v", err)
		}
		return
	}
	if len(out) > 2*1024 {
		t.Fatalf("超出体积预算: %d", len(out))
	}
}
