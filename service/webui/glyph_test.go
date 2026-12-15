package webui

import (
	"strings"
	"testing"
)

// noEmojiGlyphs are symbols that look like icons but are not emoji: no
// colour emoji font has them, and a device whose fonts lack them draws a
// box. The power symbols (Unicode 9) were the WebUI's shut-down icon (#192).
var noEmojiGlyphs = []rune{'⏻', '⏼', '⏽', '⏾', '⭘'}

func TestPagesUseNoBoxGlyphs(t *testing.T) {
	for name, page := range map[string]string{"settings.html": settingsPage, "login.html": loginPage} {
		for _, r := range noEmojiGlyphs {
			if strings.ContainsRune(page, r) {
				t.Errorf("%s has %U, which most phones and Linux desktops draw as a box", name, r)
			}
		}
	}
}
