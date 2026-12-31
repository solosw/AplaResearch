package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var gatewayPaths = map[string]string{"anthropic": "/messages", "openai": "/chat/completions", "responses": "/responses"}
var gatewayID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

const gatewayFile = "gateway.json"
const maxGatewayBytes = 256 << 10

type gatewayModel struct {
	ID          string `json:"id"`
	ServiceOnly bool   `json:"serviceOnly,omitempty"`
}
type gatewayProvider struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	BaseURL  string         `json:"baseURL"`
	Client   string         `json:"client"`
	Upstream string         `json:"upstream"`
	Models   []gatewayModel `json:"models"`
	APIKey   string         `json:"apiKey,omitempty"`
	HasKey   bool           `json:"hasKey,omitempty"`
	ClearKey bool           `json:"clearKey,omitempty"`
}
type gatewayChoice struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}
type gatewayConfig struct {
	Enabled   bool              `json:"enabled"`
	Revision  string            `json:"revision"`
	Providers []gatewayProvider `json:"providers"`
	Chat      gatewayChoice     `json:"chat"`
	Fast      gatewayChoice     `json:"fast"`
	Jev       gatewayChoice     `json:"jev"`
	Embedding gatewayChoice     `json:"embedding"`
	Image     gatewayChoice     `json:"image"`
}

func validGatewayModel(id string) bool {
	return id != "" && len(id) <= 256 && !strings.HasPrefix(id, "-") && strings.IndexFunc(id, unicode.IsSpace) < 0 && strings.IndexFunc(id, unicode.IsControl) < 0 && !credential.MatchString(id)
}

func (p gatewayProvider) validate() error {
	if !gatewayID.MatchString(p.ID) || p.Name == "" || len(p.Name) > 128 || strings.IndexFunc(p.Name, unicode.IsControl) >= 0 || credential.MatchString(p.Name) {
		return errors.New("提供商名称或标识无效")
	}
	if gatewayPaths[p.Client] == "" || gatewayPaths[p.Upstream] == "" {
		return errors.New("请选择支持的模型协议")
	}
	if len(p.APIKey) > 8192 || strings.IndexFunc(p.APIKey, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return errors.New("上游密钥含无效字符或过长")
	}
	if p.BaseURL == "" && p.APIKey == "" && len(p.Models) == 0 {
		return nil
	}
	u := parseHTTPURL(p.BaseURL)
	if len(p.BaseURL) > 2048 || u == nil || strings.ContainsAny(p.BaseURL, "?%") {
		return errors.New("请使用 HTTP 或 HTTPS 地址，不含凭据、查询参数或片段")
	}
	for _, component := range strings.Split(u.Path, "/") {
		if component == "." || component == ".." {
			return errors.New("请填写规范的上游地址")
		}
	}
	for protocol, path := range gatewayPaths {
		if strings.HasSuffix(u.Path, path) && protocol != p.Upstream {
			return errors.New("上游接口路径与所选协议不符")
		}
	}
	return nil
}

func (p gatewayProvider) rootURL() string {
	u, _ := url.Parse(p.BaseURL)
	if suffix := gatewayPaths[p.Upstream]; suffix != "" && strings.HasSuffix(u.Path, suffix) {
		return strings.TrimSuffix(p.BaseURL, suffix)
	}
	if strings.HasSuffix(u.Path, "/v1") {
		return p.BaseURL
	}
	return p.BaseURL + "/v1"
}

func (p gatewayProvider) endpoint() string { return p.rootURL() + gatewayPaths[p.Upstream] }

func (cfg gatewayConfig) validate() error {
	ids, names := map[string]bool{}, map[string]bool{}
	models := map[gatewayChoice]gatewayModel{}
	for _, p := range cfg.Providers {
		if err := p.validate(); err != nil {
			return err
		}
		name := strings.ToLower(p.Name)
		if ids[p.ID] || names[name] {
			return errors.New("提供商名称或标识重复")
		}
		ids[p.ID], names[name] = true, true
		if cfg.Enabled && len(p.Models) == 0 {
			return errors.New("请为每个提供商选择模型")
		}
		for _, m := range p.Models {
			ref := gatewayChoice{p.ID, m.ID}
			if _, exists := models[ref]; exists || !validGatewayModel(m.ID) {
				return errors.New("模型 ID 无效或重复")
			}
			models[ref] = m
		}
	}
	for _, ref := range []gatewayChoice{cfg.Chat, cfg.Fast, cfg.Jev, cfg.Embedding, cfg.Image} {
		if _, ok := models[ref]; !ok && ref != (gatewayChoice{}) {
			return errors.New("模型用途引用了未选择的模型")
		}
	}
	if (cfg.Enabled && cfg.Chat.Provider == "") || models[cfg.Chat].ServiceOnly {
		return errors.New("请选择可用于聊天的新会话默认模型")
	}
	return nil
}

func loadGateway() (gatewayConfig, error) {
	var cfg gatewayConfig
	root, err := os.OpenRoot(".")
	if err != nil {
		return cfg, err
	}
	defer root.Close()
	data, err := readExtensionFile(root, gatewayFile, maxGatewayBytes)
	if errors.Is(err, os.ErrNotExist) {
		return gatewayConfig{Enabled: true, Providers: []gatewayProvider{}}, nil
	}
	invalid := errors.New("模型网关设置无效，请检查插件数据目录中的网关文件和权限")
	if err != nil || json.Unmarshal(data, &cfg) != nil {
		return gatewayConfig{}, invalid
	}
	// 1.23.1 stored a single provider at the top level of the same shared file.
	if cfg.Providers == nil {
		var old struct {
			gatewayProvider
			Model string
		}
		if json.Unmarshal(data, &old) != nil || old.Client == "" {
			return gatewayConfig{}, invalid
		}
		old.ID, old.Name = "default", "提供商 1"
		if old.Model != "" {
			old.Models = []gatewayModel{{ID: old.Model}}
			cfg.Chat = gatewayChoice{old.ID, old.Model}
		}
		cfg.Providers = []gatewayProvider{old.gatewayProvider}
	}
	if cfg.validate() != nil {
		return gatewayConfig{}, invalid
	}
	return cfg, nil
}

func (cfg gatewayConfig) prepare(p *gatewayProvider) error {
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.Name = strings.TrimSpace(p.Name)
	if p.ClearKey {
		p.APIKey = ""
	} else if p.APIKey == "" {
		for _, saved := range cfg.Providers {
			if saved.ID != p.ID || saved.APIKey == "" {
				continue
			}
			if saved.BaseURL != p.BaseURL {
				return errors.New("更换上游地址时请重新填写或清除密钥")
			}
			p.APIKey = saved.APIKey
		}
	}
	p.HasKey, p.ClearKey = false, false
	return nil
}

func checkGatewayFolder(workspace string, p params) error {
	if p.Folder != "" && p.Folder != workspace {
		return errors.New("工作区不匹配")
	}
	if !filepath.IsAbs(workspace) || strings.ContainsRune(workspace, 0) {
		return errors.New("请先打开工作区文件夹")
	}
	return nil
}

var staleGateway = errors.New("网关设置已被其他窗口修改，请重新打开设置")

func gatewaySettings(workspace string, p params, save bool) (any, error) {
	if err := checkGatewayFolder(workspace, p); err != nil {
		return nil, err
	}
	if save {
		lock, err := os.OpenFile(gatewayFile+".lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		defer lock.Close()
		if lockFile(lock) != nil {
			return nil, errors.New("另一个窗口正在修改模型网关，请稍后再试")
		}
	}
	cfg, err := loadGateway()
	if err != nil {
		return nil, err
	}
	if save {
		var input gatewayConfig
		if len(p.Value) > maxGatewayBytes || json.Unmarshal([]byte(p.Value), &input) != nil || input.Providers == nil {
			return nil, errors.New("模型网关设置格式无效")
		}
		if input.Revision != cfg.Revision {
			return nil, staleGateway
		}
		for i := range input.Providers {
			if err := cfg.prepare(&input.Providers[i]); err != nil {
				return nil, err
			}
		}
		if err := input.validate(); err != nil {
			return nil, err
		}
		input.Revision = rand.Text()
		data, err := json.Marshal(input)
		if err != nil || len(data) > maxGatewayBytes {
			return nil, errors.New("网关配置过大，请减少选择的模型")
		}
		if err := writePrivate(gatewayFile, data); err != nil {
			return nil, err
		}
		cfg = input
	}
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		p.HasKey = p.APIKey != ""
		p.APIKey = ""
	}
	return cfg, nil
}

func gatewayModels(ctx context.Context, workspace string, p params) (any, error) {
	if err := checkGatewayFolder(workspace, p); err != nil {
		return nil, err
	}
	var input struct {
		Revision string
		Provider gatewayProvider
	}
	if len(p.Value) > maxGatewayBytes || json.Unmarshal([]byte(p.Value), &input) != nil {
		return nil, errors.New("提供商参数无效")
	}
	cfg, err := loadGateway()
	if err != nil {
		return nil, err
	}
	if cfg.Revision != input.Revision {
		return nil, staleGateway
	}
	provider := input.Provider
	if err := cfg.prepare(&provider); err != nil {
		return nil, err
	}
	if provider.BaseURL == "" {
		return nil, errors.New("请填写上游地址")
	}
	if err := provider.validate(); err != nil {
		return nil, err
	}
	models, err := fetchGatewayModels(ctx, provider)
	if err != nil {
		return nil, err
	}
	return map[string]any{"models": models}, nil
}
