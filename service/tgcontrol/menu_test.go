package tgcontrol

import (
	"testing"

	"github.com/Protomothis/smartthings-pc-control/internal/config"
)

// knownCommands knows only the commands listed.
type knownCommands struct {
	fakeCommands
	known map[string]bool
}

func (k knownCommands) Known(name string) bool { return k.known[name] }

// The /menu leaves out what the catalogue does not have (the Linux client,
// #185) and closes up the rest two to a row.
func TestMenuKeyboardFollowsCatalogue(t *testing.T) {
	c := newTestControl(t, config.Config{})
	c.d.Commands = knownCommands{known: map[string]bool{"restart": true, "shutdown": true}}
	var got [][]string
	for _, row := range c.menuKeyboard().InlineKeyboard {
		var r []string
		for _, b := range row {
			r = append(r, b.CallbackData)
		}
		got = append(got, r)
	}
	want := [][]string{{"confirm:restart", "confirm:shutdown"}, {"cancel:menu"}}
	if len(got) != len(want) || len(got[0]) != 2 || got[0][0] != want[0][0] || got[0][1] != want[0][1] || len(got[1]) != 1 || got[1][0] != want[1][0] {
		t.Errorf("menu = %v, want %v", got, want)
	}

	c.d.Commands = knownCommands{known: map[string]bool{"lock": true, "turnscreenoff": true, "suspend": true, "restart": true, "shutdown": true}}
	if rows := c.menuKeyboard().InlineKeyboard; len(rows) != 3 || len(rows[2]) != 2 {
		t.Errorf("full catalogue menu = %v, want the 3×2 layout", rows)
	}
}
