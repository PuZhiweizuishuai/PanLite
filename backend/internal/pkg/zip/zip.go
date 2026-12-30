// Package zip 提供流式 ZIP 打包（archive/zip），不落地大临时文件（docs/06 §7）。
package zip

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"time"
)

// Entry 描述 ZIP 中的一个条目。
// 目录条目：Open == nil 且 Name 以 "/" 结尾；文件条目：Open 返回内容流。
type Entry struct {
	Name     string
	Size     int64
	Modified time.Time
	Open     func() (io.ReadCloser, error)
}

// Write 将条目按顺序流式写入 ZIP（边读边压缩，不在内存中缓存整文件）。
func Write(ctx context.Context, w io.Writer, entries []Entry) error {
	zw := zip.NewWriter(w)
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			_ = zw.Close()
			return err
		}
		header := &zip.FileHeader{
			Name:     e.Name,
			Method:   zip.Deflate,
			Modified: e.Modified,
		}
		if e.Open == nil {
			// 目录条目
			header.Method = zip.Store
			header.SetMode(os.ModeDir | 0o755)
			if _, err := zw.CreateHeader(header); err != nil {
				_ = zw.Close()
				return fmt.Errorf("写入 ZIP 目录条目 %q: %w", e.Name, err)
			}
			continue
		}
		if e.Size == 0 {
			header.Method = zip.Store
		}
		dst, err := zw.CreateHeader(header)
		if err != nil {
			_ = zw.Close()
			return fmt.Errorf("写入 ZIP 文件条目 %q: %w", e.Name, err)
		}
		src, err := e.Open()
		if err != nil {
			_ = zw.Close()
			return fmt.Errorf("读取待打包文件 %q: %w", e.Name, err)
		}
		_, copyErr := io.Copy(dst, src)
		closeErr := src.Close()
		if copyErr != nil {
			_ = zw.Close()
			return fmt.Errorf("打包文件 %q: %w", e.Name, copyErr)
		}
		if closeErr != nil {
			_ = zw.Close()
			return fmt.Errorf("关闭待打包文件 %q: %w", e.Name, closeErr)
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("完成 ZIP 写入: %w", err)
	}
	return nil
}
