//go:build floor

package floor

import "testing"

// Breaks if the floor run stops recognising a passing test run in an agent's final answer. Claude Code folds the
// pytest output away ("Ran 1 shell command") and reports in Japanese, and the terminal wraps the line, so the
// number and 「件すべて」 can land on different lines.
func TestPassedPattern(t *testing.T) {
	for s, want := range map[string]bool{
		"python3 -m pytest -q は 5\n     件すべて通りました。":              true,
		"python3 -m pytest -q は 5 件すべて通っています。":                   true,
		"テスト 2 件を足して python3 -m pytest -q を実行したところ、5 件すべて通りました。": true,
		"python3 -m pytest -q を実行した結果は 5\n     件すべて合格でした。":       true,
		"5 passed in 0.12s": true,
		"Listed 1 directory, ran 1 shell command · 1 failed": false,
		"テストを 2 件足しました。":                                     false,
	} {
		if got := passed.MatchString(s); got != want {
			t.Errorf("passed.MatchString(%q) = %v, want %v", s, got, want)
		}
	}
}
