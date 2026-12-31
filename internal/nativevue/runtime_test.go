package nativevue

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/solosw/AplaResearch/sdk/vuepage"
)

const demo = `export default {
 data(){return {name:'',result:'',show:true}},
 template:'<div><input v-model="name"><button @click="send">Go</button><span v-if="result">{{result}}</span><p v-show="show">{{name}}</p></div>',
 methods:{async send(){this.result=await apla.call('demo.echo',{name:this.name});this.show=false}}
}`

func openEngine(t testing.TB, source string) (*Engine, func(string) *Node) {
	t.Helper()
	p, err := vuepage.OpenNative(source, []string{"demo.echo"}, func(ctx context.Context, m string, raw json.RawMessage) (json.RawMessage, error) {
		var req struct{ Name string }
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return json.Marshal("reply: " + req.Name)
	})
	if err != nil {
		t.Fatal(err)
	}
	wake := make(chan struct{}, 1)
	e := Start(t.Context(), p, source, func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() {
		e.Close()
		p.Close()
		select {
		case <-e.done:
		case <-time.After(5 * time.Second):
			t.Error("VM did not stop")
		}
	})
	return e, func(want string) *Node {
		t.Helper()
		timer := time.NewTimer(6 * time.Second)
		defer timer.Stop()
		for {
			if f := e.Frame(); f != nil {
				if f.Err != nil {
					t.Fatal(f.Err)
				}
				b, _ := json.Marshal(f.Tree)
				if strings.Contains(string(b), want) {
					return f.Tree
				}
			}
			select {
			case <-wake:
			case <-timer.C:
				f, _ := json.Marshal(e.Frame())
				t.Fatalf("missing %q in %s", want, f)
			}
		}
	}
}

func TestDetachedInputReleasesFocus(t *testing.T) {
	e, wait := openEngine(t, `export default {
		data(){return {open:true,status:'close'}},
		mounted(){this.$refs.key.focus()},
		methods:{check(){this.status=document.activeElement?'retained':'released'}},
		template:'<div><input v-if="open" ref="key" type="password"><button @click="open=false">{{open?status:"closed"}}</button><button @click="check">{{status}}</button></div>'
	}`)
	root := wait("focused").Children[0]
	e.Send(Event{ID: root.Children[1].ID, Type: "click"})
	root = wait("closed").Children[0]
	e.Send(Event{ID: root.Children[1].ID, Type: "click"})
	wait("released")
}

func TestNativeURL(t *testing.T) {
	_, wait := openEngine(t, `export default {
		data(){
			const root=new URL('https://TEST.invalid')
			const local=new URL('http://[::1]:3000/v1/chat%20test?q=1#detail')
			return {path:[root.hostname,root.pathname,local.hostname,local.pathname,local.hash].join('|')}
		},template:'<p>{{path}}</p>'
	}`)
	wait("test.invalid|/|[::1]|/v1/chat%20test|#detail")
}

func TestEngineLimits(t *testing.T) {
	for _, source := range []string{
		`throw Object.create(null); export default {}`,
		`export default {data(){return {line:'a'.repeat(65536)}},template:'<p v-for="n in 300">{{line}}</p>'}`,
	} {
		e, _ := openEngine(t, source)
		select {
		case <-e.done:
		case <-time.After(6 * time.Second):
			t.Fatal("expected failed worker")
		}
		f := e.Frame()
		if f == nil || f.Err == nil || f.Err.Error() == "" {
			t.Fatal(f)
		}
	}
}

func TestCopyGesture(t *testing.T) {
	e, wait := openEngine(t, `export default {
  data(){return {status:""}},
  async mounted(){try{await navigator.clipboard.writeText("early")}catch{this.status="blocked"}},
  methods:{async copy(){await navigator.clipboard.writeText("copied");this.status="done"}},
  template:'<button @click="copy">{{status}}</button>'
 }`)
	n := wait("blocked").Children[0]
	if e.TakeClipboard() != nil {
		t.Fatal("write without gesture")
	}
	e.Send(Event{ID: n.ID, Type: "click"})
	wait("done")
	if text := e.TakeClipboard(); text == nil || *text != "copied" || e.TakeClipboard() != nil {
		t.Fatal("clipboard write not one-shot")
	}
}

func TestEngineIsolation(t *testing.T) {
	a, aw := openEngine(t, demo)
	b, bw := openEngine(t, demo)
	a.Send(Event{Type: "input", ID: aw("Go").Children[0].Children[0].ID, Value: "first"})
	b.Send(Event{Type: "input", ID: bw("Go").Children[0].Children[0].ID, Value: "second"})
	aw("first")
	bw("second")
	a.Close()
	b.Send(Event{Type: "click", ID: b.Frame().Tree.Children[0].Children[1].ID})
	bw("reply: second")
}

func BenchmarkVueEdit(b *testing.B) {
	e, wait := openEngine(b, demo)
	id := wait("Go").Children[0].Children[0].ID
	for b.Loop() {
		before := e.Frame()
		e.Send(Event{ID: id, Type: "input", Value: "new draft"})
		for e.Frame() == before {
			time.Sleep(time.Microsecond)
		}
		if err := e.Frame().Err; err != nil {
			b.Fatal(err)
		}
	}
}

func TestEngineVue(t *testing.T) {
	e, wait := openEngine(t, demo)
	tree := wait("Go").Children[0]
	input, btn := tree.Children[0], tree.Children[1]
	e.Send(Event{Type: "input", ID: input.ID, Value: "张三"})
	wait("张三")
	e.Send(Event{Type: "click", ID: btn.ID})
	tree = wait("reply: 张三").Children[0]
	if _, ok := tree.Children[3].Attr["hidden"]; !ok {
		t.Fatal("expected hidden paragraph")
	}
	if tree.Children[0].ID != input.ID {
		t.Fatal("editor was replaced")
	}
}
