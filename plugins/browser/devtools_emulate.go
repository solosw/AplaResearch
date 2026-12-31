package main

import (
	"errors"
	"fmt"
	"slices"
)

func devOption(s string) string {
	if s == "none" {
		return ""
	}
	return s
}

func (p *browserPage) devEmulate(a fields) (result, error) {
	type command struct {
		name   string
		params fields
	}
	var cmds []command
	add := func(name string, params fields) { cmds = append(cmds, command{name, params}) }
	var width, height int
	if _, ok := a["device"]; ok || a["viewport"] != nil {
		mobile := true
		scale := 1.0
		if v, ok := a["viewport"].(map[string]any); ok {
			width, height = argInt(v, "width"), argInt(v, "height")
			mobile = argBool(v, "mobile")
			if x, ok := v["scale"].(float64); ok {
				scale = x
			}
			if width < 1 || height < 1 {
				return result{}, errors.New("viewport 需要正整数 width 和 height")
			}
		} else {
			switch argString(a, "device") {
			case "phone":
				width, height = 390, 844
			case "tablet":
				width, height = 768, 1024
			case "none", "":
				add("Emulation.clearDeviceMetricsOverride", fields{})
			default:
				return result{}, errors.New("device 仅支持 phone、tablet、none")
			}
		}
		if width > 0 {
			if width > 1440 || height > 1024 || scale < 0.5 || scale > 3 || float64(width*height)*scale*scale > 4e6 {
				return result{}, errors.New("视口最大 1440 × 1024，缩放 0.5 到 3 倍，最多 400 万像素")
			}
			add("Emulation.setDeviceMetricsOverride", fields{"width": width, "height": height, "mobile": mobile, "deviceScaleFactor": scale})
		}
	}
	media, scheme, motion := p.dev.media, p.dev.scheme, p.dev.motion
	if a["media"] != nil || a["colorScheme"] != nil || a["reducedMotion"] != nil {
		if a["media"] != nil {
			media = devOption(argString(a, "media"))
		}
		if a["colorScheme"] != nil {
			scheme = devOption(argString(a, "colorScheme"))
		}
		if a["reducedMotion"] != nil {
			motion = ""
			if argBool(a, "reducedMotion") {
				motion = "reduce"
			}
		}
		if !slices.Contains([]string{"", "print", "screen"}, media) || !slices.Contains([]string{"", "dark", "light"}, scheme) {
			return result{}, errors.New("无效的 media 或 colorScheme")
		}
		features := []fields{}
		if scheme != "" {
			features = append(features, fields{"name": "prefers-color-scheme", "value": scheme})
		}
		if motion != "" {
			features = append(features, fields{"name": "prefers-reduced-motion", "value": motion})
		}
		add("Emulation.setEmulatedMedia", fields{"media": media, "features": features})
	}
	for _, opt := range []struct{ key, method, field string }{
		{"locale", "Emulation.setLocaleOverride", "locale"}, {"timezone", "Emulation.setTimezoneOverride", "timezoneId"},
		{"userAgent", "Emulation.setUserAgentOverride", "userAgent"}, {"vision", "Emulation.setEmulatedVisionDeficiency", "type"},
	} {
		if a[opt.key] != nil {
			val := devOption(argString(a, opt.key))
			if opt.key == "vision" && val == "" {
				val = "none"
			}
			add(opt.method, fields{opt.field: val})
		}
	}
	if g, ok := a["geolocation"].(map[string]any); ok {
		if len(g) == 0 {
			add("Emulation.clearGeolocationOverride", fields{})
		} else {
			lat, latOK := g["latitude"].(float64)
			lon, lonOK := g["longitude"].(float64)
			accuracy, _ := g["accuracy"].(float64)
			if !latOK || !lonOK || lat < -90 || lat > 90 || lon < -180 || lon > 180 || accuracy < 0 {
				return result{}, errors.New("请提供有效的 latitude 和 longitude")
			}
			add("Emulation.setGeolocationOverride", fields{"latitude": lat, "longitude": lon, "accuracy": accuracy})
		}
	}
	if a["network"] != nil {
		network := devOption(argString(a, "network"))
		latency, down, up := 0, -1, -1
		switch network {
		case "offline", "":
		case "slow3g":
			latency, down, up = 400, 500000/8, 500000/8
		case "fast3g":
			latency, down, up = 150, 1600000/8, 750000/8
		case "fast4g":
			latency, down, up = 40, 9000000/8, 1500000/8
		default:
			return result{}, errors.New("不支持此网络类型")
		}
		add("Network.emulateNetworkConditions", fields{"offline": network == "offline", "latency": latency, "downloadThroughput": down, "uploadThroughput": up})
	}
	if a["cache"] != nil {
		add("Network.setCacheDisabled", fields{"cacheDisabled": !argBool(a, "cache")})
	}
	if a["javascript"] != nil {
		add("Emulation.setScriptExecutionDisabled", fields{"value": !argBool(a, "javascript")})
	}
	if cpu, ok := a["cpu"].(float64); ok {
		if cpu < 1 || cpu > 100 {
			return result{}, errors.New("CPU 减速倍率应为 1 至 100")
		}
		add("Emulation.setCPUThrottlingRate", fields{"rate": cpu})
	}
	if len(cmds) == 0 {
		return result{}, errors.New("请指定模拟参数")
	}
	for i, cmd := range cmds {
		if err := p.call(cmd.name, cmd.params, nil); err != nil {
			return result{}, fmt.Errorf("已应用 %d 项，%s 失败：%w", i, cmd.name, err)
		}
		switch cmd.name {
		case "Emulation.setDeviceMetricsOverride", "Emulation.clearDeviceMetricsOverride":
			p.dev.viewport = width != 0
			p.width, p.height = width, height
		case "Emulation.setEmulatedMedia":
			p.dev.media, p.dev.scheme, p.dev.motion = media, scheme, motion
		}
	}
	return textResult(fields{"applied": a})
}
