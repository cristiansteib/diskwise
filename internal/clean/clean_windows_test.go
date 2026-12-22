package clean

import (
	"path/filepath"
	"testing"
)

func TestCheckRefuses(t *testing.T) {
	u := testUser(t)
	h := u.Home
	for _, p := range []string{`C:\`, "", "relative", `C:\Windows`, `c:\windows\System32`, `C:\Program Files\x`, `C:\ProgramData`, `C:\Users`,
		filepath.Dir(h), h, h + `\`, h + `\.ssh`, h + `\documents`, h + `\Library\Caches`, h + `\missing`} {
		if u.Check(p) == nil {
			t.Errorf("Check(%q) allows it", p)
		}
	}
	for _, p := range []string{h + `\Documents\work`, h + `\proj\node_modules`} {
		if err := u.Check(p); err != nil {
			t.Errorf("Check(%q): %v", p, err)
		}
	}
}
