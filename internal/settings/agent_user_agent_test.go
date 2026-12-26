package settings

import (
	"errors"
	"strings"
	"testing"

	"github.com/vioira/viorka/internal/auth"
	v1 "github.com/vioira/viorka/protocol/v1"
)

func TestAgentUserAgentTransitions(t *testing.T) {
	p := AgentUserAgentPolicy{Revision: 1, Mode: UserAgentOff, Phase: UserAgentStable}
	edit := func(action, mode, value string, ok bool) {
		t.Helper()
		next, err := p.Next(AgentUserAgentEdit{Revision: p.Revision, Action: action, Mode: mode, Value: value})
		if !ok {
			if !errors.Is(err, auth.ErrInvalid) {
				t.Fatal("invalid transition accepted", action, err)
			}
			return
		}
		if err != nil || next.Revision != p.Revision+1 || !next.Valid() {
			t.Fatal(action, err)
		}
		p = next
	}
	edit("mode", "enforce", "", false)
	for _, header := range []string{"", " leading", "trailing ", "ua\t", "u\x00a", "ua\r\nOther: injected", "ua\"", "ua\\", "ua\x7f", "流量", strings.Repeat("a", v1.MaxPanelUserAgentBytes+1)} {
		edit("configure", "", header, false)
	}
	edit("configure", "enforce", "A", false)
	edit("configure", "", "Node/1 (west)", true)
	if p.Mode != UserAgentObserve || p.Match([]string{p.Current}) == "" {
		t.Fatal("configuration must begin in observe")
	}
	for _, h := range [][]string{nil, {""}, {"foo"}, {p.Current, "x"}, {p.Current, p.Current}, {"node/1 (west)"}} {
		if p.Match(h) != "" {
			t.Fatal("non-exact header accepted")
		}
	}
	edit("mode", "bogus", "", false)
	edit("mode", "off", "", true)
	edit("mode", "enforce", "", false)
	edit("mode", "observe", "", true)
	edit("mode", "enforce", "", true)
	edit("configure", "", "B", false)
	edit("prepare", "", p.Current, false)
	edit("activate", "", "", false)
	edit("prepare", "", "B", true)
	edit("retire", "", "", false)
	edit("cancel", "", "", true)
	edit("prepare", "", "B", true)
	edit("prepare", "", "C", false)
	edit("activate", "", "", true)
	if p.Current != "B" || p.Match([]string{"Node/1 (west)"}) == "" {
		t.Fatal("activation lost overlap")
	}
	edit("cancel", "", "", false)
	edit("rollback", "", "", true)
	if p.Current != "Node/1 (west)" || p.Secondary != "B" {
		t.Fatal("rollback lost overlap")
	}
	edit("retire", "", "", true)
	if p.Match([]string{"B"}) != "" {
		t.Fatal("retired header still allowed")
	}
}
