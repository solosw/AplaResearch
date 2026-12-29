package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"aplaresearch/internal/link"
	"github.com/solosw/AplaResearch/sdk/workdocument"
)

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
