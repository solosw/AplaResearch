package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

func TestChangesBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to a Chromium browser")
	}
	for _, size := range []string{"1100,740", "410,580"} {
		t.Run(size, func(t *testing.T) { testChangesBrowser(t, browser, size) })
	}
}

func TestSnapshotBrowser(t *testing.T) {
	browser := os.Getenv("APLA_VUE_BROWSER")
	if browser == "" {
		t.Skip("set APLA_VUE_BROWSER to a Chromium browser")
	}
	const drive = `
;(async () => {
  const get = s => document.querySelector(s)
  const until = async f => { for(let i=0; i<160; i++) { if (f()) return; await new Promise(r=>setTimeout(r,25)) }; throw Error(document.body.innerText.slice(0,300)) }
  try {
    await until(() => get('.insert'))
    if (get('.refresh,nav,img') || !get('.source').textContent.includes('demo') || !get('.insert').textContent.includes('<img src=x>') || get('.remove .numbers span').textContent !== '10') throw Error('snapshot rendering')
    await apla.call('fixture', {})
    await until(() => get('.details').textContent.includes('new.bin'))
    if (get('.patch') || !document.body.innerText.includes('二进制文件')) throw Error('stale patch')
    if (document.querySelectorAll('.tab').length !== 2) throw Error('lost queued snapshot or duplicate tab')
    get('.tab-path[title="old.go"]').click()
    await until(() => get('.insert')?.textContent.includes('updated'))
    get('.active .tab-close').click()
    await until(() => get('.details').textContent.includes('new.bin'))
    if (document.querySelectorAll('.tab').length !== 1 || get('.patch')) throw Error('close snapshot')
    get('.tab-close').click()
    await until(() => !get('.tabs') && !get('.details'))
    await apla.call('report', {})
  } catch (e) { await apla.call('report',{failure:e.message}) }
})()
`
	results := make(chan string, 1)
	inbox := make(chan json.RawMessage, 2)
	inbox <- json.RawMessage(`{"caller":"demo","path":"old.go","diff":"--- a/old.go\n+++ b/old.go\n@@ -10 +10 @@\n-old\n+<img src=x>\n"}`)
	page, err := vuepage.Open("const snapshotMode = true;\n"+changesJS+drive, []string{"files.take", "fixture", "report"}, func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		switch method {
		case "files.take":
			select {
			case value := <-inbox:
				return value, nil
			default:
				return json.RawMessage("null"), nil
			}
		case "fixture":
			inbox <- json.RawMessage(`{"caller":"demo","path":"old.go","diff":"@@ -1 +1 @@\n-old\n+updated\n"}`)
			inbox <- json.RawMessage(`{"caller":"demo","path":"new.bin","binary":true,"diff":""}`)
		case "report":
			var req struct{ Failure string }
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			results <- req.Failure
		}
		return json.RawMessage("true"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	runChangesBrowser(t, browser, "410,580", page, results)
}

func testChangesBrowser(t *testing.T, browser, size string) {
	const drive = `
;(async () => {
  const get = selector => document.querySelector(selector)
  const text = () => document.body.innerText
  const file = name => [...document.querySelectorAll('.file')].find(b => b.querySelector('b').textContent === name)
  const delay = ms => new Promise(resolve => setTimeout(resolve, ms))
  const check = (ok, reason) => { if (!ok) throw Error(reason) }
  async function until(test, reason) {
    for (let i = 0; i < 160; i++) {
      if (test()) return
      await delay(25)
    }
    throw Error(reason)
  }
  try {
    await until(() => get('.insert'), 'initial diff')
    check(get('.file[aria-current]') === file('new.go') && text().includes('old.go →'), 'rename target')
    const mask = el => getComputedStyle(el, '::before').maskImage
    check(mask(file('new.go')).includes('data:image/svg+xml') && mask(file('new.go')) === mask(get('.tab-path')), 'Go file and tab icons')
    check(mask(file('new.go')) !== mask(file('large.txt')), 'unknown file fallback')
    check(get('.count').textContent === '5+' && text().includes('仅显示部分变更'), 'list truncation')
    check(text().includes('差异已截断') && text().includes('重命名') && text().includes('未跟踪'), 'labels')
    check(get('.details .added').textContent === '+2' && get('.details .deleted').textContent === '−1', 'line counts')
    const nums = kind => [...get(kind).querySelectorAll('.numbers span')].map(s => s.textContent).join(',')
    check(nums('.context') === '10,13' && nums('.remove') === '11,' && nums('.insert') === ',14', 'hunk numbers')
    check(nums('.insert:last-child') === ',30', 'second hunk')
    check(!get('img') && text().includes('<img src=x>'), 'unescaped patch')
    const list = get('nav').getBoundingClientRect(), details = get('section').getBoundingClientRect()
    check(innerWidth <= 660 ? list.bottom <= details.top : list.right <= details.left, 'layout')
    check(get('.patch').clientHeight > 80 && get('.patch').scrollWidth > get('.patch').clientWidth && get('.patch').offsetHeight - get('.patch').clientHeight >= 10, 'patch scrolling')
    check(document.documentElement.scrollWidth === innerWidth && document.documentElement.scrollHeight <= innerHeight, 'page overflow')
    check(getComputedStyle(get('.added')).color === 'rgb(100, 200, 150)', 'theme color')
    file('gone.go').click()
    await until(() => text().includes('正在读取差异'), 'loading')
    file('image.png').click()
    await until(() => text().includes('二进制文件'), 'binary')
    await delay(300)
    check(!get('.patch') && !get('[role=alert]:not([hidden])') && file('image.png').hasAttribute('aria-current'), 'late response')
    get('.refresh').click()
    await Vue.nextTick()
    check(get('.refresh').disabled, 'refresh loading')
    await until(() => !get('.refresh').disabled && text().includes('二进制文件'), 'refresh selection')
    file('gone.go').click()
    await until(() => text().includes('文件已失效'), 'diff error')
    file('unmerged.txt').click()
    await until(() => text().includes('++merged'), 'combined diff')
    check(get('.file[aria-current] .status').textContent === '冲突' && !get('.numbers'), 'combined conflict')
    await apla.call('fixture', {state:'target'})
    await until(() => get('.more') && file('large.txt').hasAttribute('aria-current'), 'reused tab')
    check(get('.lines').children.length === 800, 'initial batch')
    get('.more').click()
    await until(() => !get('.more') && get('.lines').children.length === 902, 'next batch')
    get('.patch').scrollTop = 320
    get('.tab-path[title="src/new.go"]').click()
    await until(() => get('.details')?.textContent.includes('new.go') && get('.insert'), 'switch tab')
    file('large.txt').click()
    await until(() => get('.patch')?.scrollTop === 320 && get('.lines').children.length === 902, 'restore expanded diff')
    check(document.querySelectorAll('.tab-path[title="large.txt"]').length === 1, 'duplicate file tab')
    get('.tab-path[title="src/new.go"]').nextElementSibling.click()
    await until(() => !get('.tab-path[title="src/new.go"]'), 'close background tab')
    check(get('.active .tab-path').title === 'large.txt', 'close changed active tab')
    await apla.call('fixture', {state:'missing'})
    await until(() => text().includes('未找到 missing.go') && !get('.patch'), 'stale target')
    await apla.call('fixture', {state:'error'})
    get('.refresh').click()
    await until(() => text().includes('无法读取仓库') && !get('.file'), 'list error')
    await apla.call('fixture', {state:'empty'})
    get('.refresh').click()
    await until(() => text().includes('工作区没有变更') && get('.count').textContent === '0', 'empty list')
    await apla.call('report', {})
  } catch (err) { await apla.call('report', {failure: err.message + '\n' + text().slice(0, 500)}) }
})()
`
	results := make(chan string, 1)
	inbox := make(chan string, 1)
	inbox <- "src/new.go"
	var state atomic.Value
	page, err := vuepage.Open(changesJS+drive, []string{"files.take", "files.changes", "fixture", "report"}, func(_ context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		var req struct{ Path, Failure, State string }
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		switch method {
		case "report":
			results <- req.Failure
		case "fixture":
			state.Store(req.State)
			switch req.State {
			case "target":
				inbox <- "large.txt"
			case "missing":
				inbox <- "missing.go"
			}
		case "files.take":
			select {
			case path := <-inbox:
				return json.Marshal(map[string]string{"path": path})
			default:
				return json.RawMessage("null"), nil
			}
		case "files.changes":
			switch req.Path {
			case "":
				switch state.Load() {
				case "error":
					return nil, errors.New("无法读取仓库")
				case "empty":
					return json.RawMessage(`{"files":[]}`), nil
				}
				return json.RawMessage(`{"truncated":true,"files":[
					{"path":"image.png","status":"??","tone":"added"},
					{"path":"src/new.go","oldPath":"src/old.go","status":"RM","tone":"modified"},
					{"path":"gone.go","status":" D","tone":"deleted"},
					{"path":"large.txt","status":"A ","tone":"added"},
					{"path":"unmerged.txt","status":"UU","tone":"conflict"}]}`), nil
			case "src/new.go":
				patch := "已暂存\ndiff --git a/src/old.go b/src/new.go\n--- a/src/old.go\n+++ b/src/new.go\n@@ -10,2 +13,2 @@\n context\n-old\n+<img src=x>" + strings.Repeat("x", 200) + "\n未暂存\ndiff --git a/src/new.go b/src/new.go\n--- a/src/new.go\n+++ b/src/new.go\n@@ -29,0 +30 @@\n+++value\n"
				return json.Marshal(gitPatch{Path: req.Path, Diff: patch, Truncated: true})
			case "gone.go":
				time.Sleep(200 * time.Millisecond)
				return nil, errors.New("文件已失效")
			case "image.png":
				return json.Marshal(gitPatch{Path: req.Path, Binary: true})
			case "unmerged.txt":
				return json.Marshal(gitPatch{Path: req.Path, Diff: "diff --cc unmerged.txt\n@@@ -1 -1 +1 @@@\n- left\n -right\n++merged\n"})
			case "large.txt":
				return json.Marshal(gitPatch{Path: req.Path, Diff: "@@ -0,0 +1,901 @@\n" + strings.Repeat("+x\n", 901)})
			default:
				return nil, errors.New("unexpected path")
			}
		}
		return json.RawMessage("true"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	page.SetTheme(vuepage.NewTheme("vs-dark", map[string]string{"editor.background": "#151517", "editor.foreground": "#eeeeee", "gitDecoration.addedResourceForeground": "#64c896"}))
	runChangesBrowser(t, browser, size, page, results)
}

func runChangesBrowser(t *testing.T, browser, size string, page *vuepage.Page, results <-chan string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--window-size="+size, "--user-data-dir="+t.TempDir(), "--disable-background-networking", "--disable-component-update", "--no-first-run", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", page.URL())
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process.Signal(os.Interrupt) != nil {
			cancel()
		}
		cmd.Wait()
	}()
	select {
	case problem := <-results:
		if problem != "" {
			t.Fatal(problem)
		}
	case <-ctx.Done():
		t.Fatal("browser did not finish")
	}
}
