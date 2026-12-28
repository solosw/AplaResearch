package pages

import "context"

// A ZIP is read by the desktop, including when the active kernel is remote.
var nativeZIP func(context.Context) (string, error)

type zipPicker struct {
	cancel context.CancelFunc
	done   <-chan zipSelection
}

type zipSelection struct {
	path string
	err  error
}

func (p *zipPicker) start(d *Desktop) {
	ctx := d.ctx
	if d.active != nil {
		ctx = d.active.ctx
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan zipSelection, 1)
	p.cancel, p.done = cancel, done
	choose := nativeZIP
	go func() {
		defer cancel()
		path, err := choose(ctx)
		if ctx.Err() == nil {
			done <- zipSelection{path, err}
			d.invalidate()
		}
	}()
}

func (p *zipPicker) stop() {
	if p.cancel != nil {
		p.cancel()
	}
	*p = zipPicker{}
}

func (m *pluginManager) receiveZIP() {
	select {
	case r := <-m.zipPicker.done:
		m.zipPicker.stop()
		m.focusPath = true
		if r.err != nil {
			m.problem = "无法打开文件选择器，请手动输入本机 ZIP 文件的绝对路径。"
		} else if r.path != "" {
			m.problem = ""
			m.path.SetText(r.path)
		}
	default:
	}
}
