package pages

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/solosw/AplaResearch/sdk/vuepage"
	"github.com/solosw/AplaResearch/sdk/webasset"
)

const registerPage = "apla.layout.registerPage"
const updatePage = "apla.layout.updatePage"

var uiRegistrations = map[string]UIRegion{
	registerPage:                        UITab,
	"apla.layout.registerSidebarButton": UISidebar,
	"apla.layout.registerToolbarButton": UIToolbar,
	"apla.layout.registerTab":           UITab,
	"apla.layout.registerRightPanel":    UIRight,
	"apla.layout.registerBottomPanel":   UIBottom,
	"apla.layout.registerStatusItem":    UIStatus,
	"apla.settings.registerSection":     UISettings,
}

func isUIMethod(method string) bool {
	return uiRegistrations[method] != "" || method == updatePage || method == "apla.layout.unregister" || method == "apla.settings.getValue"
}

type uiRequest struct {
	UIItem
	Field string `json:"field,omitempty"`
	page  *pageRegistration
}

// Only the session supplied by the client can identify the owner of a widget.
func decodeUIRequest(method string, params json.RawMessage) (*uiRequest, error) {
	invalid := errors.New("无效的插件界面参数")
	limit := 128 << 10
	if method == registerPage {
		limit = 1 << 20
	}
	if len(params) > limit || !utf8.Valid(params) || !json.Valid(params) {
		return nil, invalid
	}
	var req uiRequest
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if method == updatePage {
		var change struct{ ID, Title string }
		if dec.Decode(&change) != nil || !validUIID(change.ID) || !validUITitle(change.Title) {
			return nil, invalid
		}
		return &uiRequest{UIItem: UIItem{ID: change.ID, Title: change.Title}}, nil
	}
	if method == registerPage {
		var page pageRegistration
		if dec.Decode(&page) != nil || !validUIID(page.ID) || !validUITitle(page.Title) || page.TitleEn != "" && !validUITitle(page.TitleEn) {
			return nil, invalid
		}
		switch page.Region {
		case "":
			page.Region = UITab
		case UILeft, UITab, UIRight, UIBottom, UISettings:
		default:
			return nil, errors.New("页面位置必须为 left、tab、right、bottom 或 settings")
		}
		if page.Background && (page.Kind == "editor" || page.Region == UISettings || page.Region == UILeft) {
			return nil, invalid
		}
		if page.SSHMethod != "" && (page.Region != UITab || !slices.Contains(page.Methods, page.SSHMethod)) {
			return nil, invalid
		}
		if page.Data != nil && (page.Region != UITab || page.Kind == "editor" || len(page.Data) > 128<<10 || page.Data[0] != '{') {
			return nil, invalid
		}
		if cfg := page.GoPage; cfg != nil {
			if !nativePagesEnabled() || page.Kind != "go" || page.Region != UITab || !page.Background || page.SSHMethod != "" || page.Data != nil || page.Entry != "" || page.Source != "" || len(cfg.CSS) > 128<<10 || !strings.HasSuffix(cfg.Poll, ".poll") || vuepage.ValidateMethods(page.Methods) != nil {
				return nil, invalid
			}
			handlers := []string{cfg.Method, cfg.Poll, cfg.Ping, cfg.Close}
			if vuepage.ValidateMethods(handlers) != nil {
				return nil, invalid
			}
			for _, handler := range handlers {
				if !slices.Contains(page.Methods, handler) {
					return nil, invalid
				}
			}
			return &uiRequest{UIItem: UIItem{ID: page.ID, Title: page.Title}, page: &page}, nil
		}
		if page.Kind == "editor" {
			if page.Region != UITab || page.Entry != "" || page.Source != "" || page.Methods != nil {
				return nil, errors.New("原生编辑器只支持中间标签页，由插件二进制提供文件操作")
			}
			return &uiRequest{UIItem: UIItem{ID: page.ID, Title: page.Title}, page: &page}, nil
		}
		if page.Kind == "" && strings.HasSuffix(page.Entry, ".html") {
			page.Kind = "html"
		}
		switch page.Kind {
		case "html":
			if page.Source == "" {
				if !webasset.Valid(page.Entry) || !strings.HasSuffix(page.Entry, ".html") {
					return nil, errors.New("HTML 入口必须是插件 dist/ 或 static/ 下的 .html 文件")
				}
				if err := vuepage.ValidateMethods(page.Methods); err != nil {
					return nil, err
				}
			} else {
				if page.Entry != "" && (!validUIID(page.Entry) || !strings.HasSuffix(page.Entry, ".html")) {
					return nil, errors.New("内联 HTML 不能同时指定插件包路径")
				}
				if err := vuepage.Validate(page.Source, page.Methods); err != nil {
					return nil, err
				}
			}
		case "", "vue":
			if !validUIID(page.Entry) || !strings.HasSuffix(page.Entry, ".js") {
				return nil, errors.New("Vue 页面需要 .js 入口文件名")
			}
			if err := vuepage.Validate(page.Source, page.Methods); err != nil {
				return nil, err
			}
		default:
			return nil, errors.New("页面类型必须为 vue、html、editor 或带 goPage 的 go")
		}
		return &uiRequest{UIItem: UIItem{ID: page.ID, Title: page.Title}, page: &page}, nil
	}
	if dec.Decode(&req) != nil || !validUIID(req.ID) {
		return nil, invalid
	}
	if method == "apla.settings.getValue" {
		if !validUIID(req.Field) {
			return nil, invalid
		}
	} else if req.Field != "" {
		return nil, invalid
	}
	if uiRegistrations[method] == "" && (req.Title != "" || req.Text != "" || req.Target != "" || req.Fields != nil) {
		return nil, invalid
	}
	return &req, nil
}

func (d *Desktop) handleUI(w *workspaceSession, owner, method string, req *uiRequest) (json.RawMessage, error) {
	e := findUI(w.ui, uiKey(w, owner, req.ID))
	if method == updatePage {
		// A history item can be renamed even when its view is not mounted.
		if e != nil && e.page != nil {
			e.Title = req.Title
			e.page.registration.Title = req.Title
			e.page.registration.TitleEn = ""
			d.invalidate()
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
	if e != nil && e.page != nil && e.page.editor != nil &&
		!e.page.matches(req.page) && e.page.editor.preventClose() {
		return nil, errors.New("请先完成文件操作并保存修改，再移除或替换编辑器")
	}
	switch method {
	case "apla.layout.unregister":
		d.unregisterUI(w, owner, req.ID)
	case "apla.settings.getValue":
		value, err := d.settingValue(e, req.Field)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]string{"value": value})
	default:
		region := uiRegistrations[method]
		if req.page != nil {
			region = req.page.Region
			if cfg := req.page.GoPage; cfg != nil {
				allowed := []string{cfg.Method, cfg.Poll, cfg.Ping, cfg.Close}
				for _, m := range req.page.Methods {
					if m != owner+".badge" && !slices.Contains(allowed, m) {
						return nil, errors.New("原生控件页面包含额外的方法")
					}
				}
				for _, handler := range allowed {
					if !strings.HasPrefix(handler, owner+".") || strings.HasPrefix(handler, "workspace.") || handler == owner+".badge" || handler == owner+".take" {
						return nil, errors.New("原生控件页面的方法必须属于当前插件")
					}
				}
			}
			if method := req.page.SSHMethod; method != "" && (!strings.HasPrefix(method, owner+".") || method == owner+".badge" || method == owner+".take") {
				return nil, errors.New("SSH 授权方法必须属于当前插件")
			}
		}
		if req.page != nil && req.page.Data != nil && !slices.Contains(req.page.Methods, owner+".take") {
			return nil, errors.New("页面未声明接收数据的方法")
		}
		if err := d.registerUI(w, owner, region, req.UIItem, req.page); err != nil {
			return nil, err
		}
		if req.page != nil {
			current := findUI(w.ui, uiKey(w, owner, req.ID)).page.registration
			current.Title, current.TitleEn = req.page.Title, req.page.TitleEn
		}
		if req.page != nil && region == UITab && slices.Contains(req.page.Methods, owner+".take") {
			p := findUI(w.ui, uiKey(w, owner, req.ID)).page
			if p.inbox == nil {
				p.inbox = make(chan json.RawMessage, 16)
			}
			if data := req.page.Data; data != nil {
				req.page.Data = nil
				select {
				case p.inbox <- slices.Clone(data):
				default:
					return nil, errors.New("待处理的标签请求已满")
				}
			}
		}
		if req.page != nil && req.page.Open && w == d.active {
			d.openUI(findUI(w.ui, uiKey(w, owner, req.ID)))
		}
	}
	return json.RawMessage(`{"ok":true}`), nil
}
