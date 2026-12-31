package main

import (
	"errors"
	"time"
)

func (p *browserPage) uiMouse(phase string, x, y int, params fields) error {
	if x < 0 || y < 0 || p.width > 0 && x >= p.width || p.height > 0 && y >= p.height {
		return errors.New("坐标超出当前视口")
	}
	params["type"], params["x"], params["y"] = phase, x, y
	return p.call("Input.dispatchMouseEvent", params, nil)
}

func uiCoordinates(a fields) (uiMatch, error) {
	for _, key := range []string{"x", "y"} {
		switch n := a[key].(type) {
		case int:
			continue
		case float64:
			if n == float64(int(n)) {
				continue
			}
		}
		return uiMatch{}, errors.New("请提供整数 x 和 y 坐标")
	}
	return uiMatch{X: argInt(a, "x"), Y: argInt(a, "y")}, nil
}

type uiPoint struct {
	x, y     int
	pressure float64
}

func (p *browserPage) uiPointer(op string, start uiMatch, a fields, until time.Time) (err error) {
	mods, err := uiModifiers(argString(a, "modifiers"))
	if err != nil {
		return err
	}
	if op == "hover" {
		return p.uiMouse("mouseMoved", start.X, start.Y, fields{"modifiers": mods})
	}
	button := argString(a, "button")
	if button == "" {
		button = "left"
	}
	buttons := map[string]int{"left": 1, "right": 2, "middle": 4}[button]
	if buttons == 0 {
		return errors.New("未知鼠标按钮")
	}
	count := 1
	if a["clickCount"] != nil {
		count = argInt(a, "clickCount")
		if count != 1 && count != 2 {
			return errors.New("仅支持单击或双击")
		}
	}
	var path []uiPoint
	pressure := 0.5
	if v, ok := a["pressure"].(float64); ok {
		if v < 0 || v > 1 {
			return errors.New("压力超出范围")
		}
		pressure = v
	}
	if op == "drag" {
		if steps, ok := a["path"].([]any); ok {
			if len(steps) == 0 || len(steps) > 512 {
				return errors.New("拖拽路径应包含 1 到 512 个点")
			}
			for _, item := range steps {
				point, ok := item.([]any)
				if !ok || len(point) < 2 || len(point) > 3 {
					return errors.New("拖拽坐标无效")
				}
				x, xok := point[0].(float64)
				y, yok := point[1].(float64)
				force := pressure
				if len(point) == 3 {
					force, ok = point[2].(float64)
				}
				if !ok || !xok || !yok || force < 0 || force > 1 {
					return errors.New("拖拽坐标或压力无效")
				}
				path = append(path, uiPoint{int(x), int(y), force})
			}
		} else {
			dst, ok := a["to"].(map[string]any)
			if !ok {
				return errors.New("拖拽需要 to 或 path")
			}
			var end uiMatch
			if dst["x"] != nil && dst["y"] != nil {
				end, err = uiCoordinates(dst)
				if err != nil {
					return err
				}
			} else {
				end, err = p.uiFind("destination", dst, nil, uiMinTime(until, time.Now().Add(1500*time.Millisecond)))
				if err != nil {
					return err
				}
			}
			for i := 1; i <= 12; i++ {
				path = append(path, uiPoint{start.X + (end.X-start.X)*i/12, start.Y + (end.Y-start.Y)*i/12, pressure})
			}
		}
	}
	x, y := start.X, start.Y
	if err = p.uiMouse("mouseMoved", x, y, fields{"modifiers": mods}); err != nil {
		return err
	}
	for i := 1; i <= count; i++ {
		if err = p.uiMouse("mousePressed", x, y, fields{"modifiers": mods, "button": button, "buttons": buttons, "clickCount": i, "force": pressure}); err != nil {
			return err
		}
		for _, point := range path {
			if time.Now().After(until) {
				err = errors.New("拖拽超时")
				break
			}
			if err = p.uiMouse("mouseMoved", point.x, point.y, fields{"modifiers": mods, "button": button, "buttons": buttons, "force": point.pressure}); err != nil {
				break
			}
			x, y = point.x, point.y
		}
		// If the drag fails midway, release at the last successfully reached point.
		if p.conn == nil {
			return err
		}
		release := p.uiMouse("mouseReleased", x, y, fields{"modifiers": mods, "button": button, "clickCount": i})
		if err != nil {
			return err
		}
		if release != nil {
			return release
		}
	}
	return nil
}
