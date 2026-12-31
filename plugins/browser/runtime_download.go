package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"regexp"
	"strings"
)

const runtimeIndex = "https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json"
const runtimeBucket = "https://storage.googleapis.com/chrome-for-testing-public/"
const runtimeArchiveLimit = 512 << 20

func runtimeGet(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("Chrome for Testing 返回 HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func runtimeURL(ctx context.Context, client *http.Client, target string) (string, error) {
	resp, err := runtimeGet(ctx, client, runtimeIndex)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var index struct {
		Channels struct {
			Stable struct {
				Version   string
				Downloads struct {
					Chrome []struct{ Platform, URL string }
				}
			}
		}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&index); err != nil {
		return "", fmt.Errorf("无法解析 Chrome for Testing 版本清单：%w", err)
	}
	stable := index.Channels.Stable
	if !regexp.MustCompile(`^[0-9]+(\.[0-9]+){3}$`).MatchString(stable.Version) {
		return "", errors.New("浏览器稳定版版本号无效")
	}
	want := runtimeBucket + stable.Version + "/" + target + "/chrome-" + target + ".zip"
	for _, asset := range stable.Downloads.Chrome {
		if asset.Platform == target && asset.URL == want {
			return want, nil
		}
	}
	return "", fmt.Errorf("未找到可信的 %s 稳定版浏览器下载地址", target)
}

// HTTPS to the fixed official bucket authenticates the source. CRC32C checks
// the actual ZIP bytes against GCS object metadata, not the ZIP's own CRCs.
func downloadRuntime(ctx context.Context, client *http.Client, url string, dst io.Writer, progress func(string)) (int64, error) {
	resp, err := runtimeGet(ctx, client, url)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > runtimeArchiveLimit {
		return 0, errors.New("浏览器压缩包过大")
	}
	var expected string
	for _, value := range resp.Header.Values("X-Goog-Hash") {
		for field := range strings.SplitSeq(value, ",") {
			if sum, ok := strings.CutPrefix(strings.TrimSpace(field), "crc32c="); ok {
				expected = sum
			}
		}
	}
	if expected == "" {
		return 0, errors.New("Google Cloud Storage 未提供 CRC32C 校验值")
	}
	sum := crc32.New(crc32.MakeTable(crc32.Castagnoli))
	out := io.MultiWriter(dst, sum)
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		progress(fmt.Sprintf("正在下载 Chrome for Testing，已下载 %d MiB…", size>>20))
		n, err := io.CopyN(out, resp.Body, 4<<20)
		size += n
		if size > runtimeArchiveLimit {
			return 0, errors.New("浏览器压缩包过大")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if size == 0 || resp.ContentLength >= 0 && size != resp.ContentLength || base64.StdEncoding.EncodeToString(sum.Sum(nil)) != expected {
		return 0, errors.New("浏览器压缩包长度或 CRC32C 校验失败")
	}
	return size, ctx.Err()
}
