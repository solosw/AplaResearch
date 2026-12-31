package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/solosw/AplaResearch/sdk/nativeprompt"
)

// Only a user gesture in the active editor may start native file operations.
// Keep the original workspace and installation bound across native dialogs.
func (p *codePage) fileAction(run func(context.Context) error, done func(error)) {
	d, w, owner := p.d, p.page.session, p.page.owner
	e := d.uiEntry(d.tool)
	if p.busy || e == nil || e.page != p.page || !d.pageVisible(e) || p.page.closing || d.sessionChanging(w) {
		return
	}
	ctx := w.bind(w.ctx)
	if !documentSource(ctx, w, owner) {
		return
	}
	p.busy, p.message = true, ""
	w.calls.Add(1)
	go func() {
		defer w.calls.Add(-1)
		err := run(ctx)
		p.completed <- func() {
			p.busy = false
			if documentSource(ctx, w, owner) {
				done(err)
			}
		}
		d.invalidate()
	}()
}

func (p *codePage) openExternal(rel string) {
	if !treePath(rel) {
		return
	}
	w, owner := p.page.session, p.page.owner
	p.fileAction(func(ctx context.Context) error {
		params, err := json.Marshal(map[string]string{"path": rel})
		if err != nil {
			return err
		}
		_, err = openDocument(ctx, w, owner, params)
		return err
	}, func(err error) {
		if err != nil {
			p.message = p.d.tr("未打开文档，请检查授权、路径和文件类型", "Document not opened. Check permission, path and file type.")
			if w.endpoint == "本机" {
				p.message += p.d.tr("。也可右键在系统文件夹中显示", ". You can also right-click to show it in the file manager.")
			} else {
				p.message += p.d.tr("。SSH 临时副本上限为 640 KiB", ". SSH copies are limited to 640 KiB.")
			}
		}
	})
}

func (p *codePage) revealFile(n *fileNode) {
	w, owner := p.page.session, p.page.owner
	if w.endpoint != "本机" {
		return
	}
	rel, directory := n.rel(), n.Dir
	p.fileAction(func(ctx context.Context) error {
		cmd, err := revealCommand(w.path, rel, directory)
		if err != nil {
			return err
		}
		if !documentSource(ctx, w, owner) {
			return context.Canceled
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait()
		return nil
	}, func(err error) {
		if err != nil {
			p.message = p.d.tr("无法在系统文件夹中显示，请检查路径", "Could not show this path in the file manager")
		}
	})
}

func revealCommand(root, rel string, directory bool) (*exec.Cmd, error) {
	if !filepath.IsAbs(root) || strings.HasPrefix(filepath.ToSlash(root), "//") || (rel != "" && (!treePath(rel) || !filepath.IsLocal(filepath.FromSlash(rel)))) {
		return nil, os.ErrInvalid
	}
	name := root
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || fileLink(info) {
		return nil, os.ErrInvalid
	}
	if rel != "" {
		for part := range strings.SplitSeq(rel, "/") {
			name = filepath.Join(name, part)
			info, err = os.Lstat(name)
			if err != nil || fileLink(info) {
				return nil, os.ErrInvalid
			}
		}
	}
	if info.IsDir() != directory || !directory && !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	// Ask Finder explicitly so a directory with an application suffix cannot run.
	if runtime.GOOS == "darwin" {
		if directory {
			return exec.Command("/usr/bin/open", "-b", "com.apple.finder", name), nil
		}
		return exec.Command("/usr/bin/open", "-R", name), nil
	}
	if directory {
		return localFolderCommand(name)
	}
	if runtime.GOOS == "windows" {
		return exec.Command("explorer.exe", "/select,", name), nil
	}
	return localFolderCommand(filepath.Dir(name))
}

func (p *codePage) uploadFiles(dir *fileNode, paths []string) {
	if dir == nil || !dir.Dir || !p.tree.upload {
		return
	}
	w, owner, dest := p.page.session, p.page.owner, dir.rel()
	if dest != "" && !treePath(dest) {
		return
	}
	prompt := p.d.tr("将下列文件上传到工作区？", "Upload these files to the workspace?")
	count := 0
	p.fileAction(func(ctx context.Context) error {
		if paths == nil {
			selected, err := pickUploadFiles(ctx)
			if err != nil {
				return err
			}
			paths = selected
		}
		if len(paths) == 0 {
			return nil
		}
		if len(paths) > uploadPickerLimit {
			return errUploadSelectionLimit
		}
		var files []*os.File
		defer func() {
			for _, f := range files {
				f.Close()
			}
		}()
		for _, name := range paths {
			f, err := openUploadSource(name)
			if err != nil {
				return fmt.Errorf("%s · %w", filepath.Base(name), err)
			}
			files = append(files, f)
		}
		if !documentSource(ctx, w, owner) {
			return context.Canceled
		}
		if err := nativeprompt.Confirm(ctx, fmt.Sprintf("%s\n%s · %s · %s\n%s\n\n%s", prompt, w.endpoint, owner, w.path, "/"+dest, strings.Join(paths, "\n"))); err != nil {
			return err
		}
		for _, f := range files {
			if err := sendUpload(ctx, w, owner, dest, f); err != nil {
				return fmt.Errorf("%s · %w", filepath.Base(f.Name()), err)
			}
			count++
		}
		return nil
	}, func(err error) {
		if err != nil {
			p.d.notify(fmt.Sprintf(p.d.tr("已上传 %d 个文件，上传停止 · %v", "Uploaded %d files, stopped · %v"), count, err), true)
		}
		if count == 0 {
			return
		}
		p.tree.changed()
		dir.expanded = true
		p.tree.listDir(p.request, dir, func() {
			p.message = fmt.Sprintf(p.d.tr("已上传 %d 个文件", "Uploaded %d files"), count)
		})
	})
}

func openUploadSource(name string) (*os.File, error) {
	if !filepath.IsAbs(name) || filepath.Clean(name) != name || strings.HasPrefix(filepath.ToSlash(name), "//") || !treeName(filepath.Base(name)) || !utf8.ValidString(name) || strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}) >= 0 {
		return nil, os.ErrInvalid
	}
	before, err := os.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || fileLink(before) {
		return nil, errors.New("仅支持上传普通文件，不支持文件夹或链接")
	}
	f, err := os.OpenFile(name, uploadReadFlags, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() {
		f.Close()
		return nil, os.ErrInvalid
	}
	return f, nil
}

// Only the basename, workspace-relative destination and bytes cross the wire.
func sendUpload(ctx context.Context, w *workspaceSession, owner, dest string, f *os.File) error {
	if !documentSource(ctx, w, owner) {
		return context.Canceled
	}
	version := (*ctx.Value(uiSourceKey{}).(*uiSources))[owner].Version
	name := filepath.Base(f.Name())
	var token string
	defer func() {
		if token != "" && documentSource(ctx, w, owner) {
			_ = w.client.CallVersion(ctx, owner, version, owner+".upload", map[string]any{"destination": dest, "name": name, "token": token, "abort": true}, nil)
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	buf := make([]byte, 384<<10)
	for offset := int64(0); ; {
		chunk := buf[:min(int64(len(buf)), info.Size()-offset)]
		if _, err = io.ReadFull(f, chunk); err != nil {
			return err
		}
		end := offset + int64(len(chunk))
		final := end == info.Size()
		if final {
			current, err := f.Stat()
			if err != nil || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
				return errors.New("上传期间文件已变化，请重试")
			}
		}
		if !documentSource(ctx, w, owner) {
			return context.Canceled
		}
		params := map[string]any{"destination": dest, "name": name, "offset": offset, "data": chunk, "final": final}
		if token != "" {
			params["token"] = token
		}
		var result struct{ Token, Path string }
		if err := w.client.CallVersion(ctx, owner, version, owner+".upload", params, &result); err != nil {
			return err
		}
		if final && result.Path == path.Join(dest, name) {
			token = ""
			return nil
		}
		if final || result.Token == "" || len(result.Token) > 256 || token != "" && result.Token != token {
			return errors.New("编辑器返回的上传结果无效")
		}
		token, offset = result.Token, end
	}
}
