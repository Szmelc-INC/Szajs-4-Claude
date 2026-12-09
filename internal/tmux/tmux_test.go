package tmux

import (
	"strings"
	"testing"
)

func TestBindArgsPassThrough(t *testing.T) {
	a := BindArgs(Binding{Key: "C-Up", Forward: "k"})
	got := strings.Join(a, " | ")
	want := `bind-key | -n | C-Up | if-shell | -F | #{@ctp_pane} | run-shell -b "tmux send-keys -t '#{@ctp_pane}' k" | send-keys C-Up`
	if got != want {
		t.Errorf("BindArgs =\n%s\nwant\n%s", got, want)
	}
}
