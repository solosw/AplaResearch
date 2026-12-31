package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func fetchGatewayModels(ctx context.Context, provider gatewayProvider) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	models := []string{}
	seen, cursors := map[string]bool{}, map[string]bool{}
	validID := func(id string) bool {
		return validGatewayModel(id) && (provider.APIKey == "" || !strings.Contains(id, provider.APIKey))
	}
	remaining := int64(4 << 20)
	cursor := ""
	for page := 0; page < 32; page++ {
		// Only send a cursor to the configured endpoint, never follow a provider's next URL.
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.rootURL()+"/models", nil)
		if err != nil {
			return nil, errors.New("上游模型列表地址无效")
		}
		req.Header.Set("Accept", "application/json")
		query := req.URL.Query()
		if provider.Upstream == "anthropic" {
			req.Header.Set("Anthropic-Version", "2023-06-01")
			if provider.APIKey != "" {
				req.Header.Set("X-Api-Key", provider.APIKey)
			}
			query.Set("limit", "100")
			if cursor != "" {
				query.Set("after_id", cursor)
			}
		} else {
			if provider.APIKey != "" {
				req.Header.Set("Authorization", "Bearer "+provider.APIKey)
			}
			if cursor != "" {
				query.Set("after", cursor)
			}
		}
		req.URL.RawQuery = query.Encode()
		resp, err := gatewayClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("无法连接上游模型列表接口")
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("获取上游模型列表失败（HTTP %d）", resp.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, remaining+1))
		resp.Body.Close()
		if err != nil {
			return nil, errors.New("读取上游模型列表失败")
		}
		remaining -= int64(len(body))
		if remaining < 0 {
			return nil, errors.New("上游模型列表超过 4 MiB")
		}
		var result struct {
			Data    []struct{ ID string } `json:"data"`
			HasMore bool                  `json:"has_more"`
			LastID  string                `json:"last_id"`
		}
		if json.Unmarshal(body, &result) != nil || result.Data == nil {
			return nil, errors.New("上游模型列表格式无效")
		}
		for _, item := range result.Data {
			if validID(item.ID) && !seen[item.ID] {
				seen[item.ID] = true
				models = append(models, item.ID)
				if len(models) > 4096 {
					return nil, errors.New("上游模型列表超过 4096 项")
				}
			}
		}
		if !result.HasMore {
			// Leave room for the JSON-RPC envelope below its 1 MiB line limit.
			if data, _ := json.Marshal(models); len(data) > 768<<10 {
				return nil, errors.New("上游模型列表过长，请手动输入模型 ID")
			}
			return models, nil
		}
		cursor = result.LastID
		if cursor == "" && len(result.Data) > 0 {
			cursor = result.Data[len(result.Data)-1].ID
		}
		if !validID(cursor) || cursors[cursor] {
			return nil, errors.New("上游模型列表分页游标无效")
		}
		cursors[cursor] = true
	}
	return nil, errors.New("上游模型列表超过 32 页")
}
