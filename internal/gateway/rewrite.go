package gateway

import "encoding/json"

// DropThinkingBudget removes generationConfig.thinkingConfig.thinkingBudget (Gemini 4 rejects it and wants a
// thinking level instead). It returns the body unchanged and false when the field is absent.
func DropThinkingBudget(body []byte) ([]byte, bool) {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return body, false
	}
	gc, _ := m["generationConfig"].(map[string]any)
	tc, _ := gc["thinkingConfig"].(map[string]any)
	if _, ok := tc["thinkingBudget"]; !ok {
		return body, false
	}
	delete(tc, "thinkingBudget")
	if len(tc) == 0 {
		delete(gc, "thinkingConfig")
	}
	out, err := json.Marshal(m)
	if err != nil {
		return body, false
	}
	return out, true
}
