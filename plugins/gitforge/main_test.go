package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/plugins/gitforge/backend"
	"github.com/solosw/AplaResearch/sdk/rpc"
	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	r, e := backend.RunGit(t.Context(), "", append([]string{"-C", dir}, args...)...)
	if e != nil || !r.Ok() {
		t.Fatalf("%q failed: %v %s", args, e, r.Stderr)
	}
	return strings.TrimSpace(r.Stdout)
}
func checkout(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "GitForge Test")
	git(t, dir, "config", "user.email", "test@example.invalid")
	git(t, dir, "config", "commit.gpgSign", "false")
	git(t, dir, "config", "core.hooksPath", os.DevNull)
	git(t, dir, "commit", "--allow-empty", "-qm", "initial-"+name)
	if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte("sample-"+name+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	path, e := filepath.EvalSymlinks(dir)
	if e != nil {
		t.Fatal(e)
	}
	return path
}

func TestCancelledJob(t *testing.T) {
	t.Chdir(t.TempDir())
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	j := newJobs(ctx, "one")
	ended := make(chan struct{})
	v, e := j.start(func(ctx context.Context) (any, error) { defer close(ended); <-ctx.Done(); return nil, ctx.Err() })
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(v)
	if _, err := newJobs(ctx, "other").cancel(nil, raw); err == nil {
		t.Fatal("different workspace cancelled job")
	}
	if _, err := newJobs(ctx, "one").cancel(nil, raw); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("not cancelled")
	}
	stop()
	j.running.Wait()
	if entries, _ := os.ReadDir("."); len(entries) != 0 {
		t.Fatal("leftover job files")
	}
}

func buildPlugin(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "gitforge.exe")
	if out, e := exec.CommandContext(t.Context(), "go", "build", "-o", exe, ".").CombinedOutput(); e != nil {
		t.Fatalf("build: %v %s", e, out)
	}
	return exe
}
func launch(t *testing.T, exe, data, dir string) *rpc.Process {
	t.Helper()
	p, e := rpc.Start(t.Context(), exe, data, filepath.Join(data, "test.log"), dir, "test-owner")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { p.Close() })
	return p
}
func TestProcessPool(t *testing.T) {
	exe, data, dir := buildPlugin(t), t.TempDir(), checkout(t, "one")
	a, b := launch(t, exe, data, dir), launch(t, exe, data, dir)
	other := launch(t, exe, data, checkout(t, "two"))
	req := map[string]any{"id": "gitforge", "kind": "button", "folder": dir}
	if err := vuepage.Validate(pageJS, nativeMethods); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method                  string
		args                    any
		id, entry, kind, source string
		methods                 []string
	}{
		{"sidebar.activate", req, "gitforge", "page.js", "vue", pageJS, nativeMethods},
		{"gitforge.advanced", struct{}{}, "gitforge-advanced", "static/index.html", "html", "", pageMethods},
	} {
		registered := false
		err := a.Call(t.Context(), tc.method, tc.args, nil, func(_ context.Context, name string, raw json.RawMessage) (json.RawMessage, error) {
			var page struct {
				ID, Entry, Kind, Source, Region string
				Open                            bool
				Methods                         []string
			}
			if name != "apla.layout.registerPage" || json.Unmarshal(raw, &page) != nil || !page.Open || page.Region != "tab" || page.ID != tc.id || page.Entry != tc.entry || page.Kind != tc.kind || page.Source != tc.source || !slices.Equal(page.Methods, tc.methods) {
				return nil, errors.New("bad page")
			}
			registered = true
			return json.RawMessage(`{"ok":true}`), nil
		})
		if err != nil || !registered {
			t.Fatalf("%s registration: %v", tc.method, err)
		}
	}
	if err := a.Call(t.Context(), "gitforge.advanced", map[string]string{"entry": "other.html"}, nil, nil); err == nil {
		t.Fatal("accepted entry override")
	}
	text := strings.Repeat("测试行-", 51000)
	if e := os.WriteFile(filepath.Join(dir, "one.txt"), []byte(text+"\n"), 0644); e != nil {
		t.Fatal(e)
	}
	call := map[string]any{"command": "git_get_diff", "path": dir, "request": map[string]string{"path": "one.txt", "source": "worktree"}}
	var r reply
	if err := other.Call(t.Context(), "gitforge.call", call, &r, nil); err == nil {
		t.Fatal("cross-workspace request succeeded")
	}
	if err := a.Call(t.Context(), "gitforge.call", call, &r, nil); err != nil {
		t.Fatal(err)
	}
	if r.ID == "" || r.Done {
		t.Fatal("expected chunked diff")
	}
	if err := other.Call(t.Context(), "gitforge.result", r.ticket, nil, nil); err == nil {
		t.Fatal("cross-workspace ticket accepted")
	}
	var body strings.Builder
	for i := 0; !r.Done && i < 20; i++ {
		req := r.ticket
		r = reply{}
		if err := ([]*rpc.Process{b, a})[i%2].Call(t.Context(), "gitforge.result", req, &r, nil); err != nil {
			t.Fatal(err)
		}
		buf, e := base64.StdEncoding.DecodeString(r.Part)
		if e != nil {
			t.Fatal(e)
		}
		body.Write(buf)
	}
	if !r.Done || !json.Valid([]byte(body.String())) || !strings.Contains(body.String(), text) {
		t.Fatalf("bad result (%d bytes)", body.Len())
	}
}

func TestBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to Chromium")
	}
	exe, data := buildPlugin(t), t.TempDir()
	for _, name := range []string{"alpha", "bravo", "narrow", "short"} {
		t.Run(name, func(t *testing.T) { t.Parallel(); testBrowser(t, browser, exe, data, name) })
	}
}
func testBrowser(t *testing.T, browser, exe, data, name string) {
	dir := checkout(t, name)
	workspace, secondary := dir, ""
	if name == "alpha" {
		workspace = t.TempDir()
		move := func(source, group string) string {
			target := filepath.Join(workspace, group, "app")
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(source, target); err != nil {
				t.Fatal(err)
			}
			return target
		}
		dir = move(dir, "client")
		secondary = move(checkout(t, "second"), "server")
		git(t, secondary, "commit", "--allow-empty", "--author=QA <qa@example.invalid>", "-qm", "another-author")
	}
	procs := []*rpc.Process{launch(t, exe, data, workspace), launch(t, exe, data, workspace)}
	var calls atomic.Uint32
	const drive = `<script>
 const errors=[]
 addEventListener('error', e => errors.push(String(e.message || e.target?.src)))
 addEventListener('unhandledrejection', e=>errors.push(String(e.reason)))
 addEventListener('load',async()=>{
   const query = s=>document.querySelector(s)
   const text = ()=>document.body.innerText
   const stage = ()=>query('[aria-label="暂存文件"]')
   const unstage = ()=>query('[aria-label="取消暂存文件"]')
   const wait = async (test, why)=>{
     for(let i=0;i<160;i++){if(test())return; await new Promise(r=>setTimeout(r,50))}
     throw Error(why)
   }
   let error = ''
   try {
     const short = 'NAME' === 'short'
     const narrow = 'NAME' === 'narrow' || short
     const visible = el => el && el.getBoundingClientRect().width > 4 && el.getBoundingClientRect().height > 4
     const expand = () => query('[aria-label="展开本地更改"]')
     const fold = () => query('[aria-label="收起本地更改"]')
     if(short){
       await wait(()=>visible(expand()),'short folded')
       expand().click()
     }
     await wait(()=>visible(stage()) && text().includes('NAME.txt'), 'open')
     const row = stage().closest('div.cursor-pointer[title]')
     const fileIcon = row.querySelector('span[title] + svg[aria-hidden="true"]')
     const originalPath = row.title
     if (!fileIcon || getComputedStyle(fileIcon).maskImage !== 'none') throw Error('unknown file icon')
     row.title = 'src/MAIN.GO'
     if (!getComputedStyle(fileIcon).maskImage.includes('data:image/svg+xml')) throw Error('Seti file icon')
     row.title = originalPath
     const view = i => document.querySelectorAll('nav[aria-label="Git 视图"] button')[i]
     const summary = () => query('input[placeholder="提交摘要"]')
     const historyRow = () => [...document.querySelectorAll('[role="row"]')].find(r => r.innerText.includes('initial-NAME'))
     if(visible(query('.branches'))) throw Error('branch sidebar open')
     await wait(()=>visible(historyRow()),'visible history with changes')
     const log=query('.log').getBoundingClientRect(), files=query('.files').getBoundingClientRect()
     if(narrow ? files.top-log.bottom < 4 : files.left-log.right < 4) throw Error('layout')
     if(historyRow().getBoundingClientRect().height>29) throw Error('row too tall')
     const times=[...historyRow().querySelectorAll('span')].filter(s=>/^\d{2}-\d{2} \d{2}:\d{2}$/.test(s.textContent.trim()))
     if(!times.length || times[0].scrollWidth>times[0].clientWidth)throw Error('date clipped')
     const filter=query('input[placeholder="搜索提交和文件"]')
     filter.value='initial-NAME'
     filter.dispatchEvent(new Event('input',{bubbles:true}))
     filter.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}))
     await wait(()=>query('[role="dialog"]')?.innerText.includes('initial-NAME'),'inline search')
     window.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}))
     await wait(()=>!query('[role="dialog"]') && filter.value==='','reset search')
     if(narrow){
       fold().click()
       await wait(()=>visible(expand()) && !visible(stage()) && visible(historyRow()), 'fold details')
       expand().click()
       await wait(()=>visible(stage()), 'expand details')
     }
     summary().value='draft-NAME'
     summary().dispatchEvent(new Event('input',{bubbles:true}))
     const picker = () => query('button[aria-label="切换仓库"]')
     const funnel = () => query('button[aria-label="筛选提交"]')
     if(!visible(picker()) || !visible(funnel()) || query('.tools').scrollWidth > query('.tools').clientWidth) throw Error('toolbar overflow')
     if ('NAME' === 'alpha') {
       const fill = (input,value) => {input.value=value;input.dispatchEvent(new Event('input',{bubbles:true}))}
       const changeRepo = async (path) => {
         picker().click()
         await wait(()=>query('.picker input'), 'picker')
         if(query('.picker').clientWidth < 310) throw Error('picker width')
         fill(query('.picker input'),path)
         const items = () => document.querySelectorAll('.picker button[aria-pressed]')
         await wait(()=>items().length===1 && items()[0].textContent.includes(path),'find '+path)
         items()[0].click()
         await wait(()=>!query('.picker') && picker().textContent.includes(path) && !picker().disabled,'switch '+path)
       }
       await changeRepo('server/app')
       await wait(()=>summary()?.value==='' && text().includes('second.txt') && text().includes('initial-second'),'separate drafts')
       fill(summary(),'server draft')
       stage().click()
       await wait(()=>unstage()?.checked && !funnel().disabled,'stage second')
       const filterForm = async () => {
         funnel().click()
         await wait(()=>query('.history-filter .fields'),'open history filter')
         if(query('.history-filter').clientWidth < 330) throw Error('filter width')
       }
       const apply = async () => {
         button('应用').click()
         await wait(()=>!query('.history-filter'),'apply filter')
       }
       await filterForm()
       query('[aria-label="选择作者"]').click()
       const author = () => [...document.querySelectorAll('.authors button')].find(b=>b.textContent.includes('qa@example.invalid'))
       await wait(author,'author choices')
       author().click()
       const button = title => [...document.querySelectorAll('.history-filter button')].find(b=>b.innerText.trim()===title)
       button('今天').click()
       const branch = query('select[name=branch]')
       branch.value='main'
       branch.dispatchEvent(new Event('change',{bubbles:true}))
       fill(query('input[name=message]'),'ANOTHER')
       await apply()
       await wait(()=>text().includes('another-author') && !text().includes('initial-second') && funnel().innerText==='4','combined history filter')
       await filterForm()
       fill(query('input[name=message]'),'no-such-commit')
       await apply()
       await wait(()=>text().includes('没有符合筛选条件的提交'),'empty results')
       await filterForm()
       button('清空').click()
       await wait(()=>!query('.history-filter') && text().includes('initial-second') && text().includes('another-author'),'clear filter')
       await filterForm()
       fill(query('input[name=message]'),'another')
       await apply()
       await changeRepo('client/app')
       view(0).click()
       await wait(()=>visible(stage()) && summary()?.value==='draft-NAME' && visible(historyRow()) && !funnel().innerText,'restore draft and reset filter')
     }
     view(1).click()
     await wait(()=>visible(historyRow()) && !visible(stage()),'history')
     historyRow().click()
     await wait(()=>text().includes('本次提交未更改文件'), 'revision')
     view(0).click()
     await wait(()=>visible(stage()) && summary()?.value==='draft-NAME','return to draft')
     query('[aria-label="目录树"]').click()
     await wait(()=>query('[aria-label="目录树"]').getAttribute('aria-pressed') === 'true' && visible(stage()),'tree')
     if(document.documentElement.dataset.theme!=='light') throw Error('theme')
     if(stage().getBoundingClientRect().width<5)throw Error('file hidden')
     stage().parentNode.click()
     await wait(()=>text().includes('sample-NAME'), 'diff')
     if(narrow){
       await wait(()=>visible(expand()) && !visible(stage()),'fold while reviewing')
       expand().click()
       await wait(()=>visible(stage()) && text().includes('sample-NAME') && summary()?.value==='draft-NAME','diff and draft')
     }
     query('[aria-label="关闭差异"]').click()
     if(short){
       await wait(()=>visible(expand()),'short back to folded')
       expand().click()
     }
     await wait(()=>visible(stage()) && !text().includes('sample-NAME'),'return to files')
     stage().click()
     await wait(()=>unstage()?.checked,'stage')
     unstage().click()
     await wait(stage,'unstage')
     stage().click()
     await wait(unstage,'restage')
     const input=query('input[placeholder="提交摘要"]')
     input.value='commit-NAME'
     input.dispatchEvent(new Event('input',{bubbles:true}))
     const submit=()=>query('button[title^="提交已暂存"]:enabled')
     await wait(submit,'commit enabled')
     if(short && submit().getBoundingClientRect().bottom > query('.files').getBoundingClientRect().bottom) throw Error('clipped commit at '+innerWidth+'x'+innerHeight)
     submit().click()
     await wait(()=>!unstage() && text().includes('工作区没有更改') && input.value==='', 'commit')
     view(1).click()
     await wait(()=>text().includes('commit-NAME'), 'new commit in history')
     if(errors.length)throw Error('js')
   } catch(e) { error=String(e)+' '+errors.join(' / ')+' '+text().slice(0,600) }
   await window.apla.call('gitforge.report',{error})
 })
 </script>`
	report := make(chan string, 1)
	page, e := vuepage.OpenHTML("", append(pageMethods, "gitforge.report"), func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		if method == "gitforge.report" {
			var r struct{ Error string }
			if e := json.Unmarshal(raw, &r); e != nil {
				return nil, e
			}
			report <- r.Error
			return json.RawMessage("true"), nil
		}
		var result json.RawMessage
		e := procs[calls.Add(1)%2].Call(ctx, method, raw, &result, nil)
		if e != nil {
			t.Logf("%s: %v", method, e)
		}
		return result, e
	}, func(_ context.Context, file string) ([]byte, error) {
		if file == "" {
			html, err := os.ReadFile("static/index.html")
			return []byte(strings.Replace(string(html), "</body>", strings.ReplaceAll(drive, "NAME", name)+"</body>", 1)), err
		}
		if !filepath.IsLocal(file) {
			return nil, fmt.Errorf("invalid asset")
		}
		return os.ReadFile(filepath.Join("static", file))
	})
	if e != nil {
		t.Fatal(e)
	}
	defer page.Close()
	page.SetTheme(vuepage.NewTheme("vs", map[string]string{"editor.background": "#ffffff"}))
	size := "1350,860"
	if name == "bravo" {
		size = "940,690"
	} else if name == "narrow" {
		size = "480,690"
	} else if name == "short" {
		size = "480,470"
	}
	runBrowser(t, browser, size, page.URL(), report, &calls)
	if secondary != "" {
		if got := git(t, secondary, "diff", "--cached", "--name-only"); got != "second.txt" {
			t.Fatalf("wrong staging target: %s", got)
		}
		if got := git(t, secondary, "log", "-1", "--format=%s"); got != "another-author" {
			t.Fatalf("secondary history changed: %s", got)
		}
	}
	if got := git(t, dir, "log", "-1", "--format=%s"); got != "commit-"+name {
		t.Fatal(got)
	}
	if got := git(t, dir, "status", "--porcelain"); got != "" {
		t.Fatal(got)
	}
}

func runBrowser(t *testing.T, browser, size, url string, report <-chan string, calls *atomic.Uint32) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--window-size="+size, "--user-data-dir="+t.TempDir(), "--disable-background-networking", "--disable-component-update", "--no-first-run", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", url)
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if cmd.Process.Signal(os.Interrupt) != nil {
			cancel()
		}
		cmd.Wait()
	}()
	select {
	case msg := <-report:
		if msg != "" {
			t.Fatal(msg)
		}
	case <-ctx.Done():
		t.Fatalf("no browser report after %d calls", calls.Load())
	}
}

func TestSourcePage(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to Chromium")
	}
	root := t.TempDir()
	a, b := filepath.Join(root, "alpha"), filepath.Join(root, "bravo")
	for _, p := range []string{a, b} {
		if err := os.Rename(checkout(t, filepath.Base(p)), p); err != nil {
			t.Fatal(err)
		}
	}
	git(t, a, "branch", "other")
	proc := launch(t, buildPlugin(t), t.TempDir(), root)
	report := make(chan string, 1)
	var calls atomic.Uint32
	const drive = `
;(async()=>{
 const find=s=>document.querySelector(s)
 const button=text=>[...document.querySelectorAll('button')].find(b=>b.offsetWidth && b.textContent.trim()===text)
 const wait=async(test,label)=>{for(let i=0;i<180;i++){if(!find('.notice .error') && test()) return;await new Promise(r=>setTimeout(r,30))}throw Error(label)}
 const click=async text=>{await wait(()=>button(text)&&!button(text).disabled,text);button(text).click()}
 const input=(name,value)=>{const e=find('input[placeholder="'+name+'"]');e.value=value;e.dispatchEvent(new Event('input'))}
 const summary=()=>find('[placeholder="提交摘要"]')
 let error=''
 try{
   await wait(()=>button('alpha.txt'),'file')
   if(document.documentElement.scrollWidth>innerWidth)throw Error('narrow layout')
   input('提交摘要','原生提交')
   find('[aria-label="切换仓库"]').click()
   await click('bravo')
   await wait(()=>button('bravo.txt'),'second repository')
   if(summary().value) throw Error('draft leaked')
   find('[aria-label="切换仓库"]').click()
   await click('alpha')
   await wait(()=>button('alpha.txt')&&summary().value==='原生提交','restored draft')
   await click('alpha.txt')
   await wait(()=>document.body.innerText.includes('sample-alpha'),'diff')
   await click('暂存'); await click('取消暂存'); await click('暂存')
   await click('提交'); await click('取消'); await click('提交'); await click('确认提交')
   await wait(()=>summary() && !summary().value && document.body.innerText.includes('工作区干净'),'commit')
   find('[aria-label="筛选历史"]').click()
   await wait(()=>find('[placeholder="提交信息关键词"]'),'filter')
   input('提交信息关键词','原生');input('作者姓名或邮箱','GitForge');input('本地分支名，留空显示全部','main')
   await click('应用');await wait(()=>button('原生提交') && !button('initial-alpha'),'filtered history')
   await click('原生提交');await click('alpha.txt')
   await wait(()=>document.body.innerText.includes('sample-alpha'),'commit diff')
   find('[aria-label="筛选历史"]').click();await click('清空');await wait(()=>button('initial-alpha'),'reset filter')
   find('[aria-label="切换分支"]').click();await click('other');await click('确认切换分支')
   await wait(()=>find('[aria-label="切换分支"]').textContent.includes('other'),'checkout')
   find('[aria-label="推送"]').click();await wait(()=>button('确认推送'),'confirm push');await click('取消')
 }catch(e){error=String(e)+' / '+document.body.innerText.slice(0,450)}
 await apla.call('gitforge.report',{error})
})()
`
	page, err := vuepage.Open(pageJS+drive, append(nativeMethods, "gitforge.report"), func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		calls.Add(1)
		if method == "gitforge.report" {
			var r struct{ Error string }
			if err := json.Unmarshal(raw, &r); err != nil {
				return nil, err
			}
			report <- r.Error
			return json.RawMessage("true"), nil
		}
		var result json.RawMessage
		err := proc.Call(ctx, method, raw, &result, nil)
		return result, err
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	runBrowser(t, browser, "480,650", page.URL(), report, &calls)
	if got := git(t, a, "log", "main", "-1", "--format=%s"); got != "原生提交" {
		t.Fatal(got)
	}
	if got := git(t, b, "status", "--porcelain"); got != "?? bravo.txt" {
		t.Fatal(got)
	}
}
