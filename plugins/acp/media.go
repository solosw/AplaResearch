package main

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"
	"unicode"
)

// Only opaque IDs and display metadata travel in the transcript. An ID can
// be resolved only within the workspace and a thread that owns the image.
type mediaItem struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	URI      string `json:"uri,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Text     string `json:"text,omitempty"`
}

type sentAttachments struct {
	Images     []mediaItem `json:"images,omitempty"`
	References []string    `json:"references,omitempty"`
}

func saveImage(tx *sql.Tx, thread string, item mediaItem, data []byte) error {
	if _, err := tx.Exec("INSERT INTO media_blobs(id,mime,data) VALUES(?,?,?)", item.ID, item.MimeType, data); err != nil {
		return err
	}
	_, err := tx.Exec("INSERT INTO chat_media(chat,id) VALUES(?,?)", thread, item.ID)
	return err
}

// The previously empty user status column stores attachment metadata so text
// stays plain for resume and older transcripts need no migration.
func (l *turnLog) saveAttachments(tx *sql.Tx, p params) (string, error) {
	if len(p.Images) == 0 && len(p.References) == 0 {
		return "", nil
	}
	if len(p.Images) > 4 || len(p.References) > 6 {
		return "", errors.New("每条消息最多引用 6 个文件和 4 张图片")
	}
	for _, ref := range p.References {
		if !validChangePath(ref) || archiveText(ref) != ref {
			return "", errors.New("无效的引用路径")
		}
	}
	total := 0
	for _, pic := range p.Images {
		total += len(pic.Data)
		if total > maxImageData {
			return "", errors.New("图片总大小超限，请减少图片数量")
		}
		data, err := pic.decode(1568)
		if err != nil {
			return "", err
		}
		item := mediaItem{ID: newThreadID(), MimeType: pic.MimeType, Size: int64(len(data))}
		if err := saveImage(tx, l.id, item, data); err != nil {
			return "", err
		}
		l.images = append(l.images, item)
	}
	metadata, err := json.Marshal(sentAttachments{Images: l.images, References: p.References})
	return string(metadata), err
}

func (l *turnLog) recordMedia(e event) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if e.Media.ID != "" {
		if err := saveImage(tx, l.id, *e.Media, e.image); err != nil {
			return err
		}
	}
	if e.ParentID != "" {
		e.ParentID = l.childID(e.ParentID)
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO messages(chat,kind,text,status) VALUES(?,'media',?,'')", l.id, string(data)); err != nil {
		return err
	}
	return tx.Commit()
}

func readMedia(workspace, thread, id string) (imageAttachment, error) {
	missing := errors.New("当前对话找不到此图片")
	if !validThread(thread) || !validThread(id) {
		return imageAttachment{}, missing
	}
	db, err := historyDB(workspace)
	if err != nil {
		return imageAttachment{}, err
	}
	defer db.Close()
	var data []byte
	var mime string
	err = db.QueryRow(`SELECT mime,data FROM media_blobs JOIN chat_media USING(id)
 WHERE chat=? AND id=? AND length(data) BETWEEN 1 AND ? AND mime IN ('image/png','image/jpeg')`, thread, id, maxImageData/4*3).Scan(&mime, &data)
	if err != nil {
		return imageAttachment{}, missing
	}
	return imageAttachment{MimeType: mime, Data: base64.StdEncoding.EncodeToString(data)}, nil
}

// These are labels, not permission to read a path. Keep only local URIs,
// without credentials, network shares, queries, fragments or control marks.
func localMediaURI(uri string) (string, string) {
	if uri == "" || len(uri) > 3*changeMaxPath {
		return "", ""
	}
	name := strings.ReplaceAll(uri, "\\", "/")
	if strings.HasPrefix(strings.ToLower(uri), "file:") {
		u, err := url.Parse(uri)
		if err != nil || u.User != nil || u.Host != "" && u.Host != "localhost" || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.Path, "/") {
			return "", ""
		}
		name = strings.ReplaceAll(u.Path, "\\", "/")
	}
	if strings.HasPrefix(name, "//") || len(name) > changeMaxPath || archiveText(name) != name {
		return "", ""
	}
	rel := strings.TrimPrefix(name, "/")
	if len(rel) >= 3 && rel[1:3] == ":/" && (rel[0] >= 'A' && rel[0] <= 'Z' || rel[0] >= 'a' && rel[0] <= 'z') {
		rel = rel[3:]
	}
	if !validChangePath(strings.TrimPrefix(rel, "./")) {
		return "", ""
	}
	return uri, path.Base(name)
}

type resourceBlock struct {
	Type, Name, URI, MimeType, Data, Text string
	Content                               json.RawMessage
	Size                                  int64
	Resource                              *struct{ URI, MimeType, Text, Blob string }
}

// Agent chunks may be a single block or a mixed array. Tool text already
// appears in the tool card, but nested ACP media needs its own event.
func (r *updateRouter) routeContent(raw json.RawMessage, parent string, withText bool, emit func(event)) {
	if len(raw) == 0 {
		return
	}
	block := func(data json.RawMessage) {
		var b resourceBlock
		if json.Unmarshal(data, &b) != nil {
			return
		}
		if b.Type == "content" || b.Type == "" && len(b.Content) > 0 {
			data = b.Content
			b = resourceBlock{}
			if json.Unmarshal(data, &b) != nil {
				return
			}
		}
		switch b.Type {
		case "image", "resource_link", "resource":
			r.media(b, parent, emit)
		case "text", "", "diff":
			if !withText {
				return
			}
			if b.Type == "diff" {
				b.Text = contentText(data)
			}
			if b.Text == "" {
				return
			}
			if parent != "" {
				emit(event{Kind: "subagent", ID: parent, Detail: updateText(b.Text, 12<<10)})
			} else {
				emit(event{Kind: "text", Text: b.Text})
			}
		}
	}
	if raw[0] != '[' {
		block(raw)
		return
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if _, err := d.Token(); err != nil {
		return
	}
	for d.More() {
		var data json.RawMessage
		if d.Decode(&data) != nil {
			return
		}
		block(data)
	}
}

func (r *updateRouter) media(b resourceBlock, parent string, emit func(event)) {
	if r.mediaCount >= 32 {
		return
	}
	switch b.Type {
	case "resource":
		if b.Resource == nil {
			return
		}
		b.URI, b.MimeType, b.Text, b.Data = b.Resource.URI, b.Resource.MimeType, b.Resource.Text, b.Resource.Blob
	case "resource_link":
		b.Data, b.Text = "", ""
	case "image":
		b.Text = ""
	default:
		return
	}
	uri, base := localMediaURI(b.URI)
	if uri == "" && b.Type == "resource_link" {
		return
	}
	r.mediaCount++
	item := &mediaItem{URI: uri, Name: updateText(cmp.Or(b.Name, base), 256), Size: max(0, b.Size)}
	if len(b.MimeType) <= 128 && strings.IndexFunc(b.MimeType, unicode.IsControl) < 0 {
		item.MimeType = archiveText(b.MimeType)
	}
	e := event{Kind: "media", ParentID: parent, Media: item}
	if b.Type == "image" || b.Data != "" && strings.HasPrefix(b.MimeType, "image/") {
		if b.Data != "" && r.imageCount < 8 {
			r.imageCount++
			e.image, _ = (imageAttachment{MimeType: b.MimeType, Data: b.Data}).decode(4096)
		}
		if len(e.image) > 0 {
			item.ID, item.Size = newThreadID(), int64(len(e.image))
			item.Name = cmp.Or(item.Name, "图片")
		} else if uri == "" {
			item.Name = "图片无效或超出限制"
		}
	} else if b.Text != "" {
		item.Size = int64(len(b.Text))
		item.Text = clipHistory(archiveText(b.Text), 8<<10)
	}
	item.Name = cmp.Or(item.Name, "文件")
	emit(e)
}
