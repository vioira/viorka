package alerts

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
)

var field = regexp.MustCompile(`\{(rule|node|metric|basis|value|threshold|window|time|duration|duration_zh|state)\}`)

func validText(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= limit && !strings.ContainsAny(field.ReplaceAllString(s, ""), "{}")
}
func (t Template) Valid() bool {
	for _, m := range []Message{t.Trigger, t.Repeat, t.Recovery} {
		if !validText(m.Title, 192) || !validText(m.Body, 2048) {
			return false
		}
	}
	return true
}

var names = map[string]string{"probe_latency": "TCP 探针延迟", "probe_loss": "TCP 探针丢包率", "cpu": "CPU 使用率", "memory": "内存使用率", "disk": "文件系统使用率", "upload": "上行速率", "download": "下行速率", "monthly": "月流量用量", "offline": "离线时长"}

func (r Rule) unit() string {
	switch r.Metric {
	case "probe_latency":
		return " ms"
	case "offline":
		return " 分钟"
	}
	return "%"
}

func (r Rule) formatTraffic(value float64) string {
	amount := value * float64(r.thresholdByteFactor())
	units := [...]string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for i < len(units)-1 && amount >= 1024 {
		amount /= 1024
		i++
	}
	number := fmt.Sprintf("%.0f", math.Round(amount))
	if i > 0 {
		number = strings.TrimSuffix(fmt.Sprintf("%.1f", math.Round(amount*10)/10), ".0")
	}
	suffix := units[i]
	if r.Metric != "monthly" {
		suffix += "/s"
	}
	return number + " " + suffix
}

func (t Template) Render(state, node string, r Rule, value float64, at, started time.Time, zone *time.Location) Message {
	m := t.Trigger
	label := "触发"
	if state == "repeat" {
		m = t.Repeat
		label = "持续提醒"
	}
	if state == "recovery" {
		m = t.Recovery
		label = "恢复"
	}
	threshold := r.Threshold
	if r.Metric == "offline" {
		threshold = float64(r.WindowMinutes)
	}
	window := fmt.Sprintf("%d 分钟", r.WindowMinutes)
	basis := "累计用量"
	switch r.Mode {
	case "average":
		basis = window + "均值"
	case "all":
		basis = window + "最低值"
		if state == "recovery" {
			basis = window + "最高值"
		}
	case "duration":
		basis = "持续时长"
	case "gb", "percent":
		window = "本计费周期"
	}
	duration := at.Sub(started).Round(time.Second)
	valueText := fmt.Sprintf("%.2f%s", value, r.unit())
	thresholdText := fmt.Sprintf("%g%s", threshold, r.unit())
	if r.thresholdByteFactor() > 0 {
		valueText = r.formatTraffic(value)
		thresholdText = r.formatTraffic(threshold)
	}
	values := map[string]string{
		"rule": r.Name, "node": node, "metric": names[r.Metric], "basis": basis,
		"value": valueText, "threshold": thresholdText,
		"window": window, "time": at.In(zone).Format("2006-01-02 15:04:05 MST (-07:00)"),
		"duration": duration.String(), "duration_zh": chineseDuration(duration), "state": label,
	}
	render := func(s string) string {
		return field.ReplaceAllStringFunc(s, func(k string) string { return values[k[1:len(k)-1]] })
	}
	return Message{boundedText(render(m.Title), 240), boundedText(render(m.Body), 3500)}
}

func chineseDuration(d time.Duration) string {
	var parts []string
	for _, u := range []struct {
		size time.Duration
		name string
	}{{24 * time.Hour, "天"}, {time.Hour, "小时"}, {time.Minute, "分钟"}, {time.Second, "秒"}} {
		if n := d / u.size; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, u.name))
			d %= u.size
		}
	}
	if len(parts) == 0 {
		return "0 秒"
	}
	return strings.Join(parts, " ")
}

func boundedText(text string, maxRunes int) string {
	r := []rune(text)
	if len(r) <= maxRunes {
		return text
	}
	return string(r[:maxRunes-1]) + "…"
}
