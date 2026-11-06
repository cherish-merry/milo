package runner

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

// 将 base64 流保持在 Claude Code 的 10 MiB stdin 上限以内。
const MaxChatImages = 4
const MaxChatImageBytes = 2 << 20
const MaxChatImagesBytes = 6 << 20
const MaxChatRequestBytes = 9 << 20

type ChatImage struct {
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

// MaxReplayImages 是一轮重放的图片张数上限；总量沿用单条消息的 6 MiB，序列化后仍低于 stdin 硬上限。
const MaxReplayImages = 20

// 重放可合并多条已接收消息，不套用单条消息的张数限制；仍逐张完整校验。
func validateReplayImages(images []ChatImage) error {
	if len(images) > MaxReplayImages {
		return errors.New("image replay exceeds 20 images")
	}
	total := 0
	for _, image := range images {
		if err := ValidateChatImages([]ChatImage{image}); err != nil {
			return err
		}
		total += decodedImageBytes(image.Data)
	}
	if total > MaxChatImagesBytes {
		return errors.New("image replay exceeds 6 MiB")
	}
	return nil
}

// SelectReplayImages 只保留最近且放得进单轮上限的图片，返回省略张数；
// 未确认消息累积的图片因此不会让每一轮都因超限失败而永久卡住。
func SelectReplayImages(images []ChatImage) ([]ChatImage, int) {
	var kept []ChatImage
	total := 0
	for i := len(images) - 1; i >= 0 && len(kept) < MaxReplayImages; i-- {
		size := decodedImageBytes(images[i].Data)
		if total+size > MaxChatImagesBytes {
			break
		}
		if ValidateChatImages(images[i:i+1]) != nil {
			continue
		}
		total += size
		kept = append(kept, images[i])
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	return kept, len(images) - len(kept)
}

// decodedImageBytes 按标准填充 base64 计算原始字节数，不重复解码。
func decodedImageBytes(data string) int {
	return base64.StdEncoding.DecodedLen(len(data)) - (len(data) - len(strings.TrimRight(data, "=")))
}

// 内联且归属明确的图片数据绝不指定文件系统路径或远程 URL。
func ValidateChatImages(images []ChatImage) error {
	if len(images) > MaxChatImages {
		return errors.New("at most 4 images are allowed")
	}
	total := 0
	for i, item := range images {
		format := ""
		switch item.MediaType {
		case "image/png":
			format = "png"
		case "image/jpeg":
			format = "jpeg"
		default:
			return errors.New("only PNG and JPEG images are supported")
		}
		if len(item.Data) > base64.StdEncoding.EncodedLen(MaxChatImageBytes) {
			return errors.New("each image must be at most 2 MiB")
		}
		data, err := base64.StdEncoding.Strict().DecodeString(item.Data)
		if err != nil || len(data) == 0 || len(data) > MaxChatImageBytes {
			return fmt.Errorf("image %d has invalid base64 or exceeds 2 MiB", i+1)
		}
		total += len(data)
		if total > MaxChatImagesBytes {
			return errors.New("images must total at most 6 MiB")
		}
		config, detected, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || detected != format || config.Width < 1 || config.Height < 1 || config.Width > 8192 || config.Height > 8192 || int64(config.Width)*int64(config.Height) > 16000000 {
			return fmt.Errorf("image %d is invalid or exceeds 8192 pixels per side / 16 megapixels", i+1)
		}
		if _, detected, err = image.Decode(bytes.NewReader(data)); err != nil || detected != format {
			return fmt.Errorf("image %d is corrupt", i+1)
		}
	}
	return nil
}
