package main

import "encoding/json"

func argString(a fields, k string) string { s, _ := a[k].(string); return s }
func argBool(a fields, k string) bool     { b, _ := a[k].(bool); return b }
func argInt(a fields, k string) int {
	switch v := a[k].(type) {
	case int:
		return v
	case float64:
		return int(v)
	}
	return 0
}
func textResult(v any) (result, error) {
	data, err := json.Marshal(v)
	return result{Text: string(data)}, err
}
