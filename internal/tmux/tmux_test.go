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

func TestConfigIsQuietAndExtrasWin(t *testing.T) {
	c := Config("#262626", []string{"set -g mouse off"})
	for _, want := range []string{"set -g status off", "set -sg escape-time 0", "fg=#262626"} {
		if !strings.Contains(c, want) {
			t.Errorf("config lacks %q", want)
		}
	}
	if !strings.HasSuffix(c, "set -g mouse off\n") {
		t.Errorf("extra lines must come last:\n%s", c)
	}
}
