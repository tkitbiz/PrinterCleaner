package config

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
)

// KeepValid는 cfg에서 틀린 항목만 base(마지막으로 저장한 설정)의 값으로 되돌린 설정과 cfg의 문제를 돌려준다.
// 설정 화면은 값을 바꿀 때마다 저장하므로, 한 항목이 틀렸다고 다른 항목의 변경까지 잃지 않게 하려는 것이다.
//   - 프린터의 항목은 같은 ID의 저장된 프린터 값으로 되돌린다. 아직 저장된 적 없는 프린터면 뺀다.
//   - 추가 색 하나가 틀리면 그 색만 뺀다.
//   - 항목만 되돌려서 맞지 않으면(다른 항목과 맞지 않는 경우) 그 묶음(일정·프린터 하나 등)을 되돌린다.
//   - 그래도 맞지 않으면 base를 돌려준다.
//
// cfg가 맞으면 cfg와 nil을 돌려준다. base는 맞는 설정이어야 한다.
func KeepValid(cfg, base Config) (Config, *ValidationError) {
	var verr *ValidationError
	if err := cfg.Validate(); err == nil {
		return cfg, nil
	} else if !errors.As(err, &verr) {
		return base, &ValidationError{}
	}
	cur := cfg
	for _, wide := range []bool{false, true} {
		var e *ValidationError
		if err := cur.Validate(); err == nil {
			return cur, verr
		} else if !errors.As(err, &e) {
			break
		}
		next, ok := revertFields(cur, base, e.Fields, wide)
		if !ok {
			break
		}
		cur = next
	}
	if cur.Validate() == nil {
		return cur, verr
	}
	return base, verr
}

// revertFields는 errs가 가리키는 항목을 base 값으로 되돌린다. wide면 항목이 든 묶음 전체를 되돌린다.
// 설정을 JSON 모양의 map으로 다뤄 항목 경로를 그대로 쓴다.
func revertFields(cfg, base Config, errs []FieldError, wide bool) (Config, bool) {
	c, b := toTree(cfg), toTree(base)
	if c == nil || b == nil {
		return Config{}, false
	}
	dropPrinters := map[int]bool{}
	dropColors := map[int]bool{}
	for _, e := range errs {
		path := splitPath(e.Field)
		switch {
		case len(path) >= 2 && path[0] == "printers" && isIndex(path[1]):
			i, _ := strconv.Atoi(path[1])
			cp, ok := index(c["printers"], i)
			if !ok {
				continue
			}
			bp := printerByID(b["printers"], cp["id"])
			switch {
			case bp == nil || len(path) == 2 || path[2] == "id":
				dropPrinters[i] = true
			case wide:
				c["printers"].([]any)[i] = bp
			default:
				cp[path[2]] = bp[path[2]]
			}
		case wide:
			setPath(c, path[:1], getPath(b, path[:1]))
		case len(path) == 3 && path[0] == "chart" && path[1] == "extraColors" && isIndex(path[2]):
			i, _ := strconv.Atoi(path[2])
			dropColors[i] = true
		case len(path) >= 2 && path[0] == "schedule" && path[1] == "weekdays":
			setPath(c, []string{"schedule", "weekdays"}, getPath(b, []string{"schedule", "weekdays"}))
		default:
			setPath(c, path, getPath(b, path))
		}
	}
	c["printers"] = without(c["printers"], dropPrinters)
	if ch, ok := c["chart"].(map[string]any); ok {
		ch["extraColors"] = without(ch["extraColors"], dropColors)
	}

	data, err := json.Marshal(c)
	if err != nil {
		return Config{}, false
	}
	out := Default()
	if err := json.Unmarshal(data, &out); err != nil {
		return Config{}, false
	}
	return out, true
}

func toTree(cfg Config) map[string]any {
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return nil
	}
	return m
}

// splitPath는 "printers[0].target"을 ["printers", "0", "target"]으로 나눈다.
func splitPath(field string) []string {
	return strings.FieldsFunc(field, func(r rune) bool { return r == '.' || r == '[' || r == ']' })
}

func isIndex(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

func index(list any, i int) (map[string]any, bool) {
	l, ok := list.([]any)
	if !ok || i < 0 || i >= len(l) {
		return nil, false
	}
	m, ok := l[i].(map[string]any)
	return m, ok
}

func printerByID(list any, id any) map[string]any {
	l, _ := list.([]any)
	for _, p := range l {
		if m, ok := p.(map[string]any); ok && m["id"] == id && id != "" {
			return m
		}
	}
	return nil
}

func without(list any, drop map[int]bool) any {
	l, ok := list.([]any)
	if !ok || len(drop) == 0 {
		return list
	}
	idx := make([]int, 0, len(drop))
	for i := range drop {
		idx = append(idx, i)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(idx)))
	out := append([]any{}, l...)
	for _, i := range idx {
		if i >= 0 && i < len(out) {
			out = append(out[:i], out[i+1:]...)
		}
	}
	return out
}

func getPath(m map[string]any, path []string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func setPath(m map[string]any, path []string, v any) {
	if len(path) == 0 {
		return
	}
	cur := m
	for _, p := range path[:len(path)-1] {
		next, ok := cur[p].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
	cur[path[len(path)-1]] = v
}
