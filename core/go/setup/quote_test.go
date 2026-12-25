package setup

import "testing"

func TestResetCommand(t *testing.T) {
	for _, c := range []struct{ name, goos, exe, data, project, want string }{
		{"linux", "linux", "/opt/o'brien tools/buenzli", "/d a", "/p's",
			`'/opt/o'\''brien tools/buenzli' setup reset --data-dir '/d a' --project-dir '/p'\''s'`},
		{"linux, binary unknown", "linux", "", "/d", "", `buenzli setup reset --data-dir '/d'`},
		{"windows", "windows", `C:\Tools\O'Brien\my tools\buenzli.exe`, `C:\d a`, `C:\p`,
			`'C:/Tools/O'\''Brien/my tools/buenzli.exe' setup reset --data-dir 'C:/d a' --project-dir 'C:/p'` +
				` (in PowerShell: & 'C:\Tools\O''Brien\my tools\buenzli.exe' setup reset --data-dir 'C:\d a' --project-dir 'C:\p')`},
		{"windows, binary unknown", "windows", "", "", `C:\p`,
			`buenzli setup reset --project-dir 'C:/p' (in PowerShell: buenzli setup reset --project-dir 'C:\p')`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := resetCommand(c.goos, c.exe, c.data, c.project); got != c.want {
				t.Errorf("resetCommand(%q, %q, %q, %q) = %q, want %q", c.goos, c.exe, c.data, c.project, got, c.want)
			}
		})
	}
}
