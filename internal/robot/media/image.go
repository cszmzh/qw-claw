package media

import (
	"encoding/base64"
	"fmt"
	"net/http"

	"github.com/cszmzh/qw-claw/internal/schema"
)

const (
	// MaxImages 一轮用户消息最多携带的图片数
	MaxImages = 4
	// MaxImageBytes 单张图片解码后的大小上限
	MaxImageBytes = 5 << 20
	// ImageOnlyPrompt 只有图片、没有文字时补上的文本
	ImageOnlyPrompt = "（见附图）"
)

// NewImage 按文件头识别格式，通过后编成内联图片。
func NewImage(data []byte) (schema.Image, error) {
	if len(data) > MaxImageBytes {
		return schema.Image{}, fmt.Errorf("图片超过 %dMB", MaxImageBytes>>20)
	}
	mime := http.DetectContentType(data)
	switch mime {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
	default:
		return schema.Image{}, fmt.Errorf("图片格式不支持（%s），仅支持 JPEG、PNG、GIF、WebP", mime)
	}
	return schema.Image{MIME: mime, Data: base64.StdEncoding.EncodeToString(data)}, nil
}
