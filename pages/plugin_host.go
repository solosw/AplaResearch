package pages

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"aplaresearch/internal/vuepage"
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
		if dec.Decode(&page) != nil || !validUIID(page.ID) || !validUITitle(page.Title) {
			return nil, invalid
		}
		switch page.Region {
		case "":
			page.Region = UITab
		case UILeft, UITab, UIRight, UIBottom, UISettings:
		default:
			return nil, errors.New("页面位置必须为 left、tab、right、bottom 或 settings")
		}
		if page.Kind == "editor" {
			if page.Region != UITab || page.Entry != "" || page.Source != "" || page.Methods != nil {
				return nil, errors.New("原生编辑器只支持中间标签页，由插件二进制提供文件操作")
			}
			return &uiRequest{UIItem: UIItem{ID: page.ID, Title: page.Title}, page: &page}, nil
		}
		if page.Kind != "" && page.Kind != "vue" || !validUIID(page.Entry) || !strings.HasSuffix(page.Entry, ".js") {
			return nil, errors.New("页面需要 id、title 和 .js 入口文件名")
		}
		if err := vuepage.Validate(page.Source, page.Methods); err != nil {
			return nil, err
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
		}
		if err := d.registerUI(w, owner, region, req.UIItem, req.page); err != nil {
			return nil, err
		}
		if req.page != nil && req.page.Open && w == d.active {
			d.openUI(findUI(w.ui, uiKey(w, owner, req.ID)))
		}
	}
	return json.RawMessage(`{"ok":true}`), nil
}
