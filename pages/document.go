package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk/workdocument"
)

func openPageURL(ctx context.Context, w *workspaceSession, owner string, params json.RawMessage, bound func() bool) (json.RawMessage, error) {
	var req struct{ URL string }
	decoder := json.NewDecoder(bytes.NewReader(params))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || req.URL == "" {
		return nil, errors.New("无效的网页链接参数")
	}
	if err := workdocument.OpenURL(ctx, owner, req.URL, func() bool { return bound() && documentSource(ctx, w, owner) }); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"ok":true}`), nil
}

type editorRequest struct {
	Path         string
	Line, Column int
	provider     string
	directory    bool
	current      func() bool
}

func (d *Desktop) openEditor(ctx context.Context, w *workspaceSession, owner string, params json.RawMessage, current func() bool) (json.RawMessage, error) {
	var req editorRequest
	decoder := json.NewDecoder(bytes.NewReader(params))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || req.Path == "" || req.Line < 0 || req.Column < 0 || req.Column > 0 && req.Line == 0 {
		return nil, errors.New("无效的编辑器定位参数")
	}
	if !documentSource(ctx, w, owner) || !current() {
		return nil, context.Canceled
	}
	rel, err := workdocument.EditorPath(w.path, req.Path, w.endpoint == "本机" && runtime.GOOS == "windows")
	if err != nil {
		return nil, err
	}
	var provider *link.Plugin
	for _, src := range *ctx.Value(uiSourceKey{}).(*uiSources) {
		if src.Editor {
			if provider != nil {
				return nil, errors.New("已启用多个文件编辑器，请只启用一个")
			}
			provider = src
		}
	}
	if provider == nil {
		return nil, errors.New("请先启用工作区文件编辑器插件")
	}
	paths := []string{rel}
	var result struct{ Items []DragItem }
	err = w.client.CallVersion(ctx, provider.ID, provider.Version, provider.ID+".identify", map[string]any{"paths": paths}, &result)
	if err != nil || validateDrop(paths, result.Items) != nil {
		return nil, errors.New("文件编辑器无法识别该工作区路径")
	}
	req.Path, req.provider, req.directory, req.current = rel, provider.ID, result.Items[0].Kind == "directory", current
	return d.submitHost(hostCall{ctx: ctx, client: w.client, pluginID: owner, editor: &req, reply: make(chan hostReply, 1)})
}

// Only the window thread may select a tab or modify the editor's document list.
func (d *Desktop) showEditor(w *workspaceSession, call hostCall) (json.RawMessage, error) {
	req := call.editor
	if w == nil || d.active != w || d.sessionChanging(w) || !req.current() ||
		!w.currentUISource(call.ctx, call.pluginID) || !w.currentUISource(call.ctx, req.provider) {
		return nil, errors.New("请切回原工作区后重试")
	}
	for _, src := range *w.uiSources.Load() {
		if src.Editor && src.ID != req.provider {
			return nil, errors.New("已启用多个文件编辑器，请只启用一个")
		}
	}
	e := findUI(w.ui, uiKey(w, req.provider, req.provider))
	if !e.pinnedEditor() || e.page.closing {
		return nil, errors.New("工作区文件编辑器不可用")
	}
	if e.page.editor == nil {
		e.page.editor = newCodePage(d, e.page, e.key)
	}
	p := e.page.editor
	if p.busy || p.discard != nil || req.directory && p.tree.mode != "" && p.tree.mode != "search" {
		return nil, errors.New("请先完成文件编辑器中的操作后重试")
	}
	d.openUI(e)
	if req.directory {
		p.tree.revealDirectory(p, req.Path)
	} else {
		p.openFile(req.Path, req.Line, req.Column)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func openDocument(ctx context.Context, w *workspaceSession, owner string, params json.RawMessage) (json.RawMessage, error) {
	var req struct{ Path string }
	decoder := json.NewDecoder(bytes.NewReader(params))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || req.Path == "" {
		return nil, errors.New("无效的文档路径参数")
	}
	if !documentSource(ctx, w, owner) {
		return nil, context.Canceled
	}
	var err error
	switch {
	case w.endpoint == "本机":
		err = workdocument.OpenLocal(ctx, owner, w.path, req.Path)
	case strings.HasPrefix(w.endpoint, sshPrefix):
		err = workdocument.OpenRemote(ctx, w.ctx, owner, w.endpoint, w.path, req.Path, func(rel string) ([]byte, error) {
			return readDocumentCopy(ctx, w, owner, rel)
		})
	default:
		return nil, errors.New("无法确认工作区来源")
	}
	if err != nil {
		// A remote peer's error may contain private paths or file contents.
		return nil, errors.New("未打开文档，请确认授权、文件类型及当前工作区内的路径")
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func documentSource(ctx context.Context, w *workspaceSession, owner string) bool {
	path, bound := link.WorkspaceFromContext(ctx)
	return bound && path != "" && path == w.path && ctx.Err() == nil && w.ctx.Err() == nil && sessionFromContext(ctx) == w && w.currentUISource(ctx, owner)
}

// Recheck the original workspace and installation after native confirmation.
func readDocumentCopy(ctx context.Context, w *workspaceSession, owner, rel string) ([]byte, error) {
	if !documentSource(ctx, w, owner) || !strings.HasPrefix(w.endpoint, sshPrefix) {
		return nil, context.Canceled
	}
	sources := ctx.Value(uiSourceKey{}).(*uiSources)
	data, err := w.client.DocumentCopy(ctx, owner, (*sources)[owner].Version, rel)
	if !documentSource(ctx, w, owner) {
		return nil, context.Canceled
	}
	return data, err
}
