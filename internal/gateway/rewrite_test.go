package gateway

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDropThinkingBudget(t *testing.T) {
	in := []byte(`{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"temperature":0.5,"thinkingConfig":{"thinkingBudget":1024}}}`)
	out, changed := DropThinkingBudget(in)
	if !changed {
		t.Fatal("changed=false, want true")
	}
	var got, want map[string]any
	_ = json.Unmarshal(out, &got)
	_ = json.Unmarshal([]byte(`{"contents":[{"parts":[{"text":"hi"}]}],"generationConfig":{"temperature":0.5}}`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %s", out)
	}
}

func TestDropThinkingBudgetKeepsOtherThinkingFields(t *testing.T) {
	out, changed := DropThinkingBudget([]byte(`{"generationConfig":{"thinkingConfig":{"thinkingBudget":-1,"includeThoughts":true}}}`))
	var got map[string]any
	_ = json.Unmarshal(out, &got)
	tc := got["generationConfig"].(map[string]any)["thinkingConfig"].(map[string]any)
	if !changed || tc["includeThoughts"] != true || tc["thinkingBudget"] != nil {
		t.Fatalf("got %s changed=%v", out, changed)
	}
}

func TestDropThinkingBudgetNoop(t *testing.T) {
	in := []byte(`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"high"}}}`)
	out, changed := DropThinkingBudget(in)
	if changed || string(out) != string(in) {
		t.Fatalf("changed=%v out=%s, want unchanged", changed, out)
	}
}
