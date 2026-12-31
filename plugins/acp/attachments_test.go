package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAttachmentsFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{"src/hello world.go": "package hello\n", "src/auth.json": "not public", ".env.local": "private", "src/private.pem": "private", "large.go": strings.Repeat("x", maxReferenceFile+1), "binary": "\x00", "config.txt": "password=do-not-send", "README.md": "read me"} {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	for rel, target := range map[string]string{"alias.go": outside, "link": filepath.Join(root, "src")} {
		if err := os.Symlink(target, filepath.Join(root, rel)); err != nil {
			t.Log(err)
		}
	}
	if err := os.Link(outside, filepath.Join(root, "hardlink.txt")); err != nil {
		t.Log(err)
	}
	raw, err := listReferences(root, params{Folder: root, Value: "GO"})
	if err != nil {
		t.Fatal(err)
	}
	if got := raw.(map[string]any)["files"]; !reflect.DeepEqual(got, []string{"src/hello world.go"}) {
		t.Fatal(got)
	}
	// Metadata listing must not load text to test for credentials.
	raw, err = listReferences(root, params{Value: "config"})
	if err != nil || !reflect.DeepEqual(raw.(map[string]any)["files"], []string{"config.txt"}) {
		t.Fatal(raw, err)
	}
	if _, err = listReferences(root, params{Folder: outside}); err == nil {
		t.Fatal("mismatched workspace")
	}
	for _, bad := range []string{"../outside.go", outside, "src/../README.md", "src//hello world.go", "src\\hello world.go", "src/auth.json", ".env.local", "src/private.pem", "large.go", "binary", "config.txt", "alias.go", "link/hello world.go", "hardlink.txt", "src", "README.md:stream", ""} {
		if b, err := attachBlocks(root, params{References: []string{bad}}, true, nil); err == nil || b != nil {
			t.Fatalf("unsafe reference %q", bad)
		}
	}
	input := []map[string]string{{"type": "text", "text": "question"}}
	if b, err := attachBlocks("", params{}, false, input); err != nil || !reflect.DeepEqual(b, input) {
		t.Fatal(b, err)
	}
	p := params{References: []string{"src/hello world.go", "README.md"}}
	blocks, err := attachBlocks(root, p, false, input)
	if err != nil || len(blocks) != 3 || blocks[0]["text"] != "question" || !strings.Contains(blocks[1]["text"], "src/hello world.go") || !strings.Contains(blocks[1]["text"], "package hello") || !strings.Contains(blocks[2]["text"], "read me") {
		t.Fatal(blocks, err)
	}
	for _, bad := range [][]string{{"README.md", "README.md"}, make([]string, 7)} {
		if _, err := attachBlocks(root, params{References: bad}, true, nil); err == nil {
			t.Fatal("unbounded references")
		}
	}
	if _, err := attachBlocks(root, p, true, []map[string]string{{"text": strings.Repeat("<", 160<<10)}}); err == nil {
		t.Fatal("encoded request oversized")
	}
}

func TestAttachmentDirectories(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"src/示例 目录", "src/.hidden", "src/secrets", "src/token=private"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "src/示例 目录/note.txt"), []byte("not shared"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "src/alias")); err != nil {
		t.Log(err)
	}
	got, err := listReferences(root, params{Folder: root, Value: "SRC/"})
	if err != nil || !reflect.DeepEqual(got.(map[string]any)["files"], []string{"src/", "src/示例 目录/", "src/示例 目录/note.txt"}) {
		t.Fatal(got, err)
	}
	p := params{Folder: root, References: []string{"src/示例 目录/"}}
	blocks, err := attachBlocks(root, p, false, nil)
	if err != nil || len(blocks) != 1 || blocks[0]["type"] != "text" || blocks[0]["text"] != "引用工作区文件夹 \"src/示例 目录/\"（仅提供相对路径，未附带目录内容）" {
		t.Fatal(blocks, err)
	}
	for _, bad := range []string{"/", "../", "src/../", "src//", "src/.hidden/", "src/secrets/", "src/token=private/", "src/alias/", "src/示例 目录/note.txt/", "src/missing/", "/src/"} {
		if _, err := attachBlocks(root, params{References: []string{bad}}, false, nil); err == nil {
			t.Fatalf("accepted folder %q", bad)
		}
	}
	if _, err := attachBlocks(root, params{References: []string{"src/", "src/"}}, false, nil); err == nil {
		t.Fatal("duplicate directory")
	}
	if err := os.Rename(filepath.Join(root, "src"), filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	if _, err := attachBlocks(root, p, false, nil); err == nil {
		t.Fatal("directory missing at send time")
	}
}

func TestAttachmentsImages(t *testing.T) {
	encode := func(kind string, width int) imageAttachment {
		var b bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, width, 3))
		var err error
		if kind == "image/png" {
			err = png.Encode(&b, img)
		} else {
			err = jpeg.Encode(&b, img, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		return imageAttachment{kind, base64.StdEncoding.EncodeToString(b.Bytes())}
	}
	a, b := encode("image/png", 1568), encode("image/jpeg", 15)
	blocks, err := attachBlocks("", params{Images: []imageAttachment{a, b}}, true, nil)
	if err != nil || len(blocks) != 2 || blocks[0]["type"] != "image" || blocks[0]["mimeType"] != a.MimeType || blocks[1]["data"] != b.Data {
		t.Fatal(blocks, err)
	}
	if _, err := attachBlocks("", params{Images: []imageAttachment{a}}, false, nil); err == nil {
		t.Fatal("agent cannot receive images")
	}
	raw, _ := base64.StdEncoding.DecodeString(b.Data)
	for _, bad := range [][]imageAttachment{
		{{a.MimeType, b.Data}}, {{"image/svg+xml", a.Data}},
		{{a.MimeType, a.Data[:len(a.Data)-8]}}, {{a.MimeType, "\n" + a.Data}},
		{{b.MimeType, "not-base64"}}, {{b.MimeType, strings.Repeat("a", maxImageData+1)}},
		{{b.MimeType, base64.StdEncoding.EncodeToString(append(raw, raw...))}},
		{encode("image/png", 1569)}, {a, b, a, b, a},
	} {
		if result, err := attachBlocks("", params{Images: bad}, true, nil); err == nil || result != nil {
			t.Fatal("accepted invalid image")
		}
	}
}

func TestAttachmentDragBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	const exercise = `
let host, handler, subscriptions=0
const mount=attachments.mounted
attachments.mounted=function(){host=this;mount.call(this)}
const register=apla.onDrag
globalThis.apla={...apla,onDrag(fn){
 const release=register(fn)
 handler=fn;subscriptions++
 return ()=>{release();handler=null;subscriptions--}
}}
;(async()=>{
 const el=s=>document.querySelector(s)
 const check=(pass,why)=>{if(!pass)throw Error(why+' '+document.body.innerText+' '+host?.error)}
 const until=async cond=>{for(let i=0;i<200;i++){if(cond())return;await new Promise(r=>setTimeout(r,20))}check(false,String(cond))}
 await until(()=>host?.profile && !host.pending)
 check(subscriptions===1,'missing page drag subscription')
 const drag=(phase,extra={})=>handler({phase,source:'workspace',region:'right',x:3,y:4,types:['Files'],...extra})
 const file={path:'src/read me.txt',name:'read me.txt',kind:'file',size:24,mime:'text/plain'}
 host.draft='unsent'
 check(drag('over',{types:['text/plain']})===false && !host.attachmentDrag,'captured plain text')
 check(drag('enter')===true && drag('over')===true,'must accept files synchronously')
 await until(()=>el('.attachment-drop')?.textContent.includes('@'))
 drag('leave');await until(()=>!el('.attachment-drop'))
 drag('enter');drag('cancel');check(!host.attachmentDrag,'did not clear cancel')
 const folder={kind:'directory',path:'src',size:65537,mime:'inode/directory'}
 check(drag('drop',{items:[file,file,folder,folder]})===true,'drop refused')
 await until(()=>el('.attachment-chips button')?.textContent.includes('@src/read me.txt'))
 check(!host.error && host.attachmentRefs.join('|')==='src/read me.txt|src/' && el('.attachment-chips').textContent.includes('@src/'),'directory drop or deduplication failed')
 host.error=''
 drag('drop',{source:'system',region:'center',items:[file,{...file,path:'deep/文档.txt'}]})
 check(host.attachmentRefs.join('|')==='src/read me.txt|src/|deep/文档.txt','wrong system references')
 drag('drop',{items:[{...folder,path:'../bad'},{...folder,path:'src/.hidden'},{...file,path:'/abs'},{...file,path:'../secret'},{...file,path:'large.txt',size:65537}]})
 check(host.attachmentRefs.length===3 && host.error.includes('64 KiB'),'unsafe paths or oversized file accepted')
 drag('drop',{items:Array.from({length:6},(_,i)=>({...file,path:'more'+i+'.md'}))})
 check(host.attachmentRefs.length===6 && host.error.includes('最多引用'),'missing reference cap')
 host.error=''
 const text=new File(['external'],'read me.txt',{type:'text/plain'})
 drag('drop',{source:'browser',files:[text]})
 check(host.error.includes('PNG') && !host.attachmentImages.length && host.attachmentRefs.length===6,'external file guessed from name')
 const canvas=document.createElement('canvas');canvas.width=40;canvas.height=40
 const image=new File([await new Promise(resolve=>canvas.toBlob(resolve,'image/png'))],'sample.png',{type:'image/png'})
 const transfer=new DataTransfer();transfer.items.add(image);transfer.items.add(image)
 const domDrag=type=>el('.feed').dispatchEvent(new DragEvent(type,{dataTransfer:transfer,bubbles:true,cancelable:true}))
 host.error=''
 check(!domDrag('dragover'),'browser dragover was not prevented')
 check(host.attachmentDrag.includes('图片'),'wrong browser hint '+host.attachmentDrag)
 check(!domDrag('drop'),'browser drop not accepted')
 await until(()=>!host.attaching && el('.attachment-chips img')?.naturalWidth===40)
 check(!host.error && !host.attachmentDrag && host.attachmentImages.length===1,'duplicate image or stale overlay')
 check(host.draft==='unsent' && !host.busy && !host.queue.length && !host.messages.length,'modified/sent draft')
 host.$.appContext.app.unmount()
 check(!handler && !subscriptions,'stale drag subscription')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "340,580", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		switch method {
		case "chat.info":
			return json.RawMessage(`{"workspace":"/work","agents":[{"name":"Demo"}]}`), nil
		case "chat.extensions", "chat.reset":
			return json.RawMessage("{}"), nil
		default:
			t.Errorf("unexpected call on file drop: %s", method)
			return nil, errors.New(method)
		}
	})
}

func TestAttachmentsBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to run")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "my folder"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "read me.txt"), []byte("demo"), 0600); err != nil {
		t.Fatal(err)
	}
	const exercise = `
globalThis.apla={...apla,onDrag:undefined}
let host
const bindAttachments=attachments.mounted
attachments.mounted=function(){host=this;bindAttachments.call(this)}
;(async()=>{
 const el=s=>document.querySelector(s)
 const check=(pass,why)=>{if(!pass)throw Error(why+' '+document.body.innerText+' '+host?.error)}
 const until=async cond=>{for(let i=0;i<200;i++){if(cond())return;await new Promise(r=>setTimeout(r,20))}check(false,String(cond))}
 await until(()=>host?.profile && !host.pending)
 el('.extras').click();await until(()=>el('.tools-menu button'))
 const refButton=[...document.querySelectorAll('.tools-menu button')].find(b=>b.textContent.includes('引用文件'))
 check(refButton,'missing file picker');refButton.click();await until(()=>el('.attachment-list button'))
 const input=el('textarea');input.focus()
 input.value='read @read';input.dispatchEvent(new Event('input',{bubbles:true}))
 await until(()=>host.attachmentQuery?.text==='read @read' && !host.attachmentQuery.loading && el('.attachment-list button'))
 input.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true,cancelable:true}))
 await until(()=>el('.attachment-chips button'))
 check(!host.busy && !host.pending && host.draft==='read ' && host.attachmentPayload().references[0]==='read me.txt','unexpected Enter')
 input.value='read @src/my';input.dispatchEvent(new Event('input',{bubbles:true}))
 await until(()=>host.attachmentQuery?.text==='read @src/my' && !host.attachmentQuery.loading && el('.attachment-list button'))
 check(el('.attachment-list b').textContent==='my folder/' && el('.attachment-list span').textContent==='src/' && el('.attachment-list svg'),'folder label or parent missing')
 el('.attachment-list button').click()
 await until(()=>host.attachmentRefs.length===2)
 check(!host.busy && host.draft==='read ' && host.attachmentRefs[1]==='src/my folder/','folder selection failed')
 const canvas=document.createElement('canvas');canvas.width=2400;canvas.height=60
 const blob=await new Promise(resolve=>canvas.toBlob(resolve,'image/png'))
 const transfer=new DataTransfer();transfer.items.add(new File([blob],'demo.png',{type:'image/png'}))
 input.dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,bubbles:true,cancelable:true}))
 await until(()=>el('.attachment-chips img')?.naturalWidth>0)
 check(el('.attachment-chips img').naturalWidth===1568,'resize failed')
 canvas.getContext('2d').fillRect(0,0,500,60)
 const dropped=new DataTransfer()
 dropped.items.add(new File([await new Promise(resolve=>canvas.toBlob(resolve,'image/png'))],'next.png',{type:'image/png'}))
 const drop=new DragEvent('drop',{dataTransfer:dropped,bubbles:true,cancelable:true})
 el('.feed').dispatchEvent(drop)
 check(drop.defaultPrevented,'legacy full-page drop not handled')
 await until(()=>host.attachmentImages.length===2)
 const files=el('.attachment-input');files.files=transfer.files;files.dispatchEvent(new Event('change'))
 await until(()=>host.attachmentImages.length===3)
 const first=host.attachmentPayload();host.clearAttachments()
 check(!host.hasAttachments && first.images.length===3,'payload not independent')
 host.restoreAttachments(first);host.attachmentImages.splice(0,1);host.attachmentRefs.pop()
 check(first.images.length===3 && first.references.length===2,'restore aliased queue')
 host.clearAttachments();const delayed=host.addImages(transfer.files);host.clearAttachments();await delayed
 check(!host.hasAttachments,'stale image leaked')
 host.restoreAttachments(first)
 await until(()=>!el('.send').disabled);el('.send').click()
 await until(()=>el('.sent-attachments'))
 check(el('.sent-attachments').textContent.includes('read me.txt') && el('.sent-attachments').textContent.includes('src/my folder/') && !host.hasAttachments,'send failed')
 await until(()=>!host.busy);check(!host.error && el('#error').hidden,'runtime error')
 await apla.call('test.done',{ok:true})
})().catch(e=>apla.call('test.done',{error:String(e)}))
`
	runChatBrowser(t, browser, "340,580", source("acp-workbench-chat-right", "right")+exercise, func(_ context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		var p params
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		switch m {
		case "chat.info":
			return json.Marshal(map[string]any{"agents": []profile{{Name: "Demo"}}, "workspace": root})
		case "chat.extensions":
			return json.RawMessage(`{"commands":[],"skills":[],"mcpServers":[]}`), nil
		case "chat.references":
			result, err := listReferences(root, p)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		case "chat.send":
			blocks, err := attachBlocks(root, p, true, nil)
			if err != nil || p.Text != "read" || len(blocks) != 5 || !strings.Contains(blocks[0]["text"], "demo") || !strings.Contains(blocks[1]["text"], "src/my folder/") || blocks[4]["type"] != "image" {
				return nil, errors.New("invalid attachment payload")
			}
			return json.RawMessage(`{"thread":"example","revision":1,"after":0}`), nil
		case "chat.poll":
			return json.RawMessage(`{"events":[{"kind":"done","text":"end_turn"}],"after":1,"busy":false}`), nil
		case "chat.reset":
			return json.RawMessage("true"), nil
		}
		return nil, errors.New(m)
	})
}
