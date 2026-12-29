package main

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"path/filepath"
	"strings"

	"github.com/solosw/AplaResearch/sdk/workdocument"
	"golang.org/x/image/draw"
)

const (
	maxPreviewData = 640 << 10
	maxImage       = 8 << 20
)

func readPath(workspace, value, action string) (any, error) {
	if action != "preview" && action != "info" {
		return nil, errors.New("无效的文件预览请求")
	}
	f, info, err := workdocument.OpenChecked(workspace, value)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if action == "info" {
		return map[string]any{"name": info.Name(), "size": info.Size(), "directory": info.IsDir()}, nil
	}
	if info.IsDir() {
		return nil, errors.New("目录无法预览")
	}
	switch strings.ToLower(filepath.Ext(info.Name())) {
	case ".png", ".jpeg", ".jpg", ".gif", ".webp":
	default:
		return nil, errors.New("只能预览图片")
	}
	if info.Size() < 0 || info.Size() > maxImage {
		return nil, errors.New("图片预览上限为 8 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxImage+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, errors.New("文件读取失败或内容已变化")
	}
	return preview(data)
}

func preview(data []byte) (any, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || max(cfg.Width, cfg.Height) > 8192 || cfg.Width*cfg.Height > 12_000_000 {
		return nil, errors.New("图片尺寸过大或格式不支持")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("图片解码失败")
	}
	if side := max(cfg.Width, cfg.Height); side > 768 {
		thumb := image.NewRGBA(image.Rect(0, 0, max(1, cfg.Width*768/side), max(1, cfg.Height*768/side)))
		draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), src, src.Bounds(), draw.Src, nil)
		src = thumb
	}
	var out bytes.Buffer
	mime := "image/png"
	if err := png.Encode(&out, src); err != nil {
		return nil, err
	}
	if out.Len() > maxPreviewData {
		out.Reset()
		mime = "image/jpeg"
		if err := jpeg.Encode(&out, src, &jpeg.Options{Quality: 80}); err != nil {
			return nil, err
		}
	}
	if out.Len() > maxPreviewData {
		return nil, errors.New("图片预览过大")
	}
	return map[string]any{"data": out.Bytes(), "mimeType": mime}, nil
}
