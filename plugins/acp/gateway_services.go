package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
)

func readGatewayBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	if r.ContentLength > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	reader := http.MaxBytesReader(w, r.Body, limit)
	if r.ContentLength < 0 {
		return io.ReadAll(reader)
	}
	// Read known-length requests directly into the forwarding buffer.
	body := make([]byte, r.ContentLength)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(reader, make([]byte, 1)); err != io.EOF {
		return nil, http.ErrContentLength
	}
	return body, nil
}

// Skip unrelated fields without making a RawMessage copy of the conversation.
type ignoredGatewayField struct{}

func (*ignoredGatewayField) UnmarshalJSON([]byte) error { return nil }

// Reject duplicate or differently cased model keys that upstream parsers
// could interpret differently. An empty ID is never a valid selection.
func gatewayJSONModel(body []byte) string {
	dec := json.NewDecoder(bytes.NewReader(body))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return ""
	}
	var id string
	var skip ignoredGatewayField
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return ""
		}
		if strings.EqualFold(name, "model") {
			if id != "" || name != "model" || dec.Decode(&id) != nil || id == "" {
				return ""
			}
		} else if dec.Decode(&skip) != nil {
			return ""
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') || dec.Decode(&skip) != io.EOF {
		return ""
	}
	return id
}

func serviceFormModel(body []byte, boundary, model string) bool {
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	found := false
	for count := 0; count < 64; count++ {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			return found
		}
		if err != nil || len(part.Header.Values("Content-Disposition")) != 1 || part.FormName() == "" {
			return false
		}
		if !strings.EqualFold(part.FormName(), "model") {
			continue
		}
		if found || part.FormName() != "model" || part.FileName() != "" || part.Header.Get("Content-Transfer-Encoding") != "" {
			return false
		}
		id, err := io.ReadAll(io.LimitReader(part, int64(len(model)+1)))
		if err != nil || string(id) != model {
			return false
		}
		found = true
	}
	return false
}

func serveGatewayService(w http.ResponseWriter, r *http.Request, p gatewayProvider, model, suffix string) {
	// SolCode limits System One, embedding and image responses separately.
	var responseLimit int64
	switch suffix {
	case "/systemone":
		responseLimit = 4 << 20
	case "/embeddings":
		responseLimit = 8 << 20
	case "/images/generations", "/images/edits":
		responseLimit = 40 << 20
	default:
		http.NotFound(w, r)
		return
	}
	contentType := r.Header.Get("Content-Type")
	mediaType, params, err := mime.ParseMediaType(contentType)
	form := mediaType == "multipart/form-data" && suffix == "/images/edits" && params["boundary"] != ""
	if err != nil || (!form && mediaType != "application/json") {
		http.Error(w, "不支持的模型服务请求格式", http.StatusUnsupportedMediaType)
		return
	}
	requestLimit := int64(16 << 20)
	if form {
		requestLimit = 40 << 20
	}
	body, err := readGatewayBody(w, r, requestLimit)
	if err != nil {
		http.Error(w, "模型服务请求读取失败或超过大小限制", http.StatusRequestEntityTooLarge)
		return
	}
	if model == "" || form && !serviceFormModel(body, params["boundary"], model) || !form && gatewayJSONModel(body) != model {
		http.Error(w, "模型服务请求无效或与所选模型不符", http.StatusBadRequest)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, p.rootURL()+suffix, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "网关上游地址无效", http.StatusBadGateway)
		return
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	if p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	resp, err := gatewayClient.Do(req)
	if err != nil {
		http.Error(w, "模型网关无法连接上游", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		if status < 400 {
			status = http.StatusBadGateway
		}
		http.Error(w, "上游模型服务请求失败 · "+http.StatusText(status), status)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil || int64(len(data)) > responseLimit {
		http.Error(w, "上游模型服务响应读取失败或超过大小限制", http.StatusBadGateway)
		return
	}
	// Some providers return HTTP 200 with an error object containing request details.
	var result struct{ Error json.RawMessage }
	if json.Unmarshal(data, &result) == nil && result.Error != nil && string(result.Error) != "null" {
		http.Error(w, "上游模型服务返回错误", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	w.Write(data)
}
